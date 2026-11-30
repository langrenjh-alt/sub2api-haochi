-- All legacy accounts/groups remain unchanged: no probes or scheduling holds on upgrade.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS fingerprint_monitor jsonb NOT NULL DEFAULT
    '{"enabled":false,"interval_minutes":10,"models":["gpt-6-astra","gpt-6.1-sol"],"pause_on_failure":false}';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS fingerprint_hold_count integer NOT NULL DEFAULT 0 CHECK (fingerprint_hold_count >= 0);

CREATE TABLE IF NOT EXISTS fingerprint_jobs (
    group_id bigint NOT NULL, account_id bigint NOT NULL, model text NOT NULL,
    next_at timestamptz NOT NULL DEFAULT now(), lease uuid, lease_until timestamptz,
    held boolean NOT NULL DEFAULT false, history jsonb NOT NULL DEFAULT '[]',
    PRIMARY KEY(group_id,account_id,model),
    FOREIGN KEY(account_id,group_id) REFERENCES account_groups(account_id,group_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS fingerprint_jobs_due ON fingerprint_jobs(next_at,account_id);
CREATE INDEX IF NOT EXISTS fingerprint_jobs_account ON fingerprint_jobs(account_id);

-- Count independent group/model holds atomically. Never toggle the manual switch,
-- reset rate-limit windows, or free a hold established by a different model/group.
CREATE OR REPLACE FUNCTION fingerprint_hold_delta() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE delta integer; aid bigint; remaining integer;
BEGIN
    IF TG_OP='DELETE' THEN delta := -OLD.held::integer; aid := OLD.account_id;
    ELSE delta := NEW.held::integer - OLD.held::integer; aid := NEW.account_id; END IF;
    IF delta<>0 THEN
        UPDATE accounts SET fingerprint_hold_count=fingerprint_hold_count+delta WHERE id=aid RETURNING fingerprint_hold_count INTO remaining;
        IF (delta=1 AND remaining=1) OR (delta=-1 AND remaining=0) THEN
            INSERT INTO scheduler_outbox(event_type,account_id) VALUES ('account_changed',aid);
        END IF;
    END IF;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS fingerprint_job_hold ON fingerprint_jobs;
CREATE TRIGGER fingerprint_job_hold AFTER UPDATE OF held OR DELETE ON fingerprint_jobs
FOR EACH ROW EXECUTE FUNCTION fingerprint_hold_delta();

-- Fence in-flight work synchronously with edits. A removed membership takes
-- its jobs/holds with it via the composite FK, including during group deletion.
CREATE OR REPLACE FUNCTION fingerprint_policy_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.fingerprint_monitor IS NOT DISTINCT FROM OLD.fingerprint_monitor AND
       NEW.deleted_at IS NOT DISTINCT FROM OLD.deleted_at AND NEW.status IS NOT DISTINCT FROM OLD.status THEN RETURN NULL; END IF;
    IF NEW.deleted_at IS NOT NULL OR NEW.status <> 'active' OR NOT (NEW.fingerprint_monitor->>'enabled')::boolean THEN
        DELETE FROM fingerprint_jobs WHERE group_id=NEW.id;
    ELSE
        DELETE FROM fingerprint_jobs WHERE group_id=NEW.id AND NOT ((NEW.fingerprint_monitor->'models') ? model);
        UPDATE fingerprint_jobs SET lease=NULL,lease_until=NULL,next_at=now(),
            held=held AND (NEW.fingerprint_monitor->>'pause_on_failure')::boolean WHERE group_id=NEW.id;
    END IF;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS fingerprint_group_policy ON groups;
CREATE TRIGGER fingerprint_group_policy AFTER UPDATE OF fingerprint_monitor,status,deleted_at ON groups
FOR EACH ROW EXECUTE FUNCTION fingerprint_policy_changed();
