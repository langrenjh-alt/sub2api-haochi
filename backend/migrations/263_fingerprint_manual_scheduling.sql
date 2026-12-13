-- Canonical human intent is separate from the externally visible switch.
-- 262's saved 429 value is the best pre-pause intent for already paused rows.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS manual_schedulable boolean NOT NULL DEFAULT true;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS fingerprint_manual_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE fingerprint_jobs ADD COLUMN IF NOT EXISTS manual_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE fingerprint_jobs ADD COLUMN IF NOT EXISTS lease_generation integer NOT NULL DEFAULT 0;
UPDATE fingerprint_jobs SET lease_generation=0 WHERE lease IS NOT NULL;
UPDATE accounts SET manual_schedulable=coalesce(rate_limit_monitor_saved_schedulable,schedulable)
 WHERE manual_schedulable IS DISTINCT FROM coalesce(rate_limit_monitor_saved_schedulable,schedulable);

CREATE OR REPLACE FUNCTION account_scheduling_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE internal_write boolean; old_auto boolean; active_429 boolean;
BEGIN
 internal_write := coalesce(current_setting('sub2api.scheduling_internal',true),'')='on'
  OR coalesce(current_setting('sub2api.group429_internal',true),'')='on';
 IF TG_OP='INSERT' THEN
  -- Legacy creators specify only schedulable; new creators send both equally.
  IF NOT NEW.schedulable THEN NEW.manual_schedulable:=false; END IF;
 ELSE
  old_auto := OLD.fingerprint_hold_count>0 OR OLD.rate_limit_monitor_permanent
   OR coalesce(OLD.rate_limit_monitor_until>clock_timestamp(),false)
   OR OLD.status<>'active' OR (OLD.auto_pause_on_expired AND coalesce(OLD.expires_at<=clock_timestamp(),false));
  -- Compatibility for direct switch writes outside an automatic pause. New API
  -- manual operations target manual_schedulable, including false -> false.
  IF NOT internal_write AND NOT old_auto
   AND NEW.manual_schedulable IS NOT DISTINCT FROM OLD.manual_schedulable
   AND NEW.schedulable IS DISTINCT FROM OLD.schedulable
   AND NEW.status IS NOT DISTINCT FROM OLD.status
   AND NEW.fingerprint_hold_count IS NOT DISTINCT FROM OLD.fingerprint_hold_count
   AND NEW.rate_limit_monitor_until IS NOT DISTINCT FROM OLD.rate_limit_monitor_until
   AND NEW.rate_limit_monitor_permanent IS NOT DISTINCT FROM OLD.rate_limit_monitor_permanent
   AND NEW.expires_at IS NOT DISTINCT FROM OLD.expires_at
   AND NEW.auto_pause_on_expired IS NOT DISTINCT FROM OLD.auto_pause_on_expired THEN
   NEW.manual_schedulable:=NEW.schedulable;
  END IF;
  IF OLD.manual_schedulable AND NOT NEW.manual_schedulable THEN
   NEW.fingerprint_manual_epoch:=OLD.fingerprint_manual_epoch+1;
  END IF;
 END IF;
 active_429:=NEW.rate_limit_monitor_permanent OR coalesce(NEW.rate_limit_monitor_until>clock_timestamp(),false);
 NEW.rate_limit_monitor_saved_schedulable:=CASE WHEN active_429 THEN NEW.manual_schedulable ELSE NULL END;
 NEW.schedulable:=NEW.manual_schedulable AND NEW.status='active'
  AND NEW.fingerprint_hold_count=0 AND NOT active_429
  AND NOT (NEW.auto_pause_on_expired AND coalesce(NEW.expires_at<=clock_timestamp(),false));
 IF TG_OP='UPDATE' AND (NEW.schedulable IS DISTINCT FROM OLD.schedulable
  OR NEW.manual_schedulable IS DISTINCT FROM OLD.manual_schedulable) THEN NEW.updated_at:=clock_timestamp(); END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS group429_schedulable_guard ON accounts;
DROP TRIGGER IF EXISTS account_scheduling_guard ON accounts;
CREATE TRIGGER account_scheduling_guard BEFORE INSERT OR UPDATE OF schedulable,manual_schedulable,
 fingerprint_hold_count,rate_limit_monitor_until,rate_limit_monitor_permanent,status,expires_at,auto_pause_on_expired ON accounts
 FOR EACH ROW EXECUTE FUNCTION account_scheduling_guard();

CREATE OR REPLACE FUNCTION refresh_group_rate_limit_hold(aid bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE deadline timestamptz; forever boolean; held boolean; previous_mode text;
BEGIN
 PERFORM id FROM accounts WHERE id=aid FOR UPDATE;
 SELECT max(paused_until),coalesce(bool_or(permanent),false) INTO deadline,forever
 FROM group_rate_limit_states WHERE account_id=aid;
 held:=forever OR coalesce(deadline>clock_timestamp(),false);
 previous_mode:=current_setting('sub2api.scheduling_internal',true);
 PERFORM set_config('sub2api.scheduling_internal','on',true);
 UPDATE accounts SET rate_limit_monitor_until=deadline,rate_limit_monitor_permanent=forever
 WHERE id=aid AND (rate_limit_monitor_until IS DISTINCT FROM deadline
  OR rate_limit_monitor_permanent IS DISTINCT FROM forever
  OR rate_limit_monitor_saved_schedulable IS DISTINCT FROM (CASE WHEN held THEN manual_schedulable ELSE NULL END)
  OR schedulable IS DISTINCT FROM (manual_schedulable AND status='active' AND fingerprint_hold_count=0 AND NOT held
    AND NOT (auto_pause_on_expired AND coalesce(expires_at<=clock_timestamp(),false))));
 IF FOUND THEN INSERT INTO scheduler_outbox(event_type,account_id) VALUES ('account_changed',aid); END IF;
 PERFORM set_config('sub2api.scheduling_internal',coalesce(previous_mode,''),true);
END $$;

-- Fence late probe completions even if a human switches off and back on before
-- the old request returns. Policy cleanup (held-only writes) remains permitted.
CREATE OR REPLACE FUNCTION fingerprint_result_manual_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE permitted boolean;
BEGIN
 IF NEW.history IS DISTINCT FROM OLD.history THEN
  SELECT manual_schedulable AND fingerprint_manual_epoch=OLD.manual_epoch INTO permitted
   FROM accounts WHERE id=OLD.account_id FOR UPDATE;
  IF NOT coalesce(permitted,false) THEN RETURN NULL; END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS fingerprint_result_manual_guard ON fingerprint_jobs;
CREATE TRIGGER fingerprint_result_manual_guard BEFORE UPDATE OF history ON fingerprint_jobs
 FOR EACH ROW EXECUTE FUNCTION fingerprint_result_manual_guard();

-- Recompute existing automatic holds without losing their human intent.
WITH changed AS (
 UPDATE accounts SET fingerprint_hold_count=fingerprint_hold_count
 WHERE deleted_at IS NULL AND (fingerprint_hold_count>0 OR rate_limit_monitor_permanent
  OR coalesce(rate_limit_monitor_until>clock_timestamp(),false)) RETURNING id
) INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM changed;
