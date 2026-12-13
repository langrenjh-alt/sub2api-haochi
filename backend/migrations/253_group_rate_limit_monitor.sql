-- Additive, disabled by default. Manual scheduling, ordinary rate limits and
-- fingerprint holds remain independent. All instances share the same counters.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS rate_limit_monitor jsonb NOT NULL DEFAULT
 '{"enabled":false,"window_minutes":10,"threshold":3,"pause_minutes":10}';
ALTER TABLE groups ADD CONSTRAINT groups_rate_limit_monitor_valid CHECK (
 jsonb_typeof(rate_limit_monitor->'enabled')='boolean' AND
 (rate_limit_monitor->>'window_minutes')::int BETWEEN 1 AND 10080 AND
 (rate_limit_monitor->>'threshold')::int BETWEEN 1 AND 10000 AND
 (rate_limit_monitor->>'pause_minutes')::int BETWEEN -1 AND 525600 AND
 rate_limit_monitor ?& ARRAY['enabled','window_minutes','threshold','pause_minutes']);
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS rate_limit_monitor_until timestamptz;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS rate_limit_monitor_permanent boolean NOT NULL DEFAULT false;

CREATE TABLE group_rate_limit_states (
 account_id bigint NOT NULL, group_id bigint NOT NULL,
 events timestamptz[] NOT NULL DEFAULT '{}',
 last_error_at timestamptz NOT NULL,
 triggered_at timestamptz,
 paused_until timestamptz,
 permanent boolean NOT NULL DEFAULT false,
 PRIMARY KEY(account_id,group_id),
 FOREIGN KEY(account_id,group_id) REFERENCES account_groups(account_id,group_id) ON DELETE CASCADE
);
CREATE INDEX group_rate_limit_states_group ON group_rate_limit_states(group_id);

CREATE FUNCTION refresh_group_rate_limit_hold(aid bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE deadline timestamptz; forever boolean;
BEGIN
 PERFORM id FROM accounts WHERE id=aid FOR UPDATE;
 SELECT max(paused_until),coalesce(bool_or(permanent),false) INTO deadline,forever
 FROM group_rate_limit_states WHERE account_id=aid;
 UPDATE accounts SET rate_limit_monitor_until=deadline,rate_limit_monitor_permanent=forever
 WHERE id=aid AND (rate_limit_monitor_until IS DISTINCT FROM deadline OR rate_limit_monitor_permanent IS DISTINCT FROM forever);
 IF FOUND THEN
  INSERT INTO scheduler_outbox(event_type,account_id) VALUES ('account_changed',aid);
 END IF;
END $$;

CREATE FUNCTION reset_group_rate_limit_429(aid bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM g.id FROM groups g JOIN account_groups ag ON ag.group_id=g.id
 WHERE ag.account_id=aid ORDER BY g.id FOR SHARE OF g;
 PERFORM id FROM accounts WHERE id=aid FOR UPDATE;
 DELETE FROM group_rate_limit_states WHERE account_id=aid;
END $$;

CREATE FUNCTION group_rate_limit_state_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN PERFORM refresh_group_rate_limit_hold(OLD.account_id);
 ELSE PERFORM refresh_group_rate_limit_hold(NEW.account_id); END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER group_rate_limit_hold AFTER INSERT OR UPDATE OR DELETE ON group_rate_limit_states
 FOR EACH ROW EXECUTE FUNCTION group_rate_limit_state_changed();

-- Policy edits start a fresh window and release ONLY this group's holds.
CREATE FUNCTION group_rate_limit_policy_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.rate_limit_monitor IS DISTINCT FROM OLD.rate_limit_monitor OR
    NEW.status IS DISTINCT FROM OLD.status OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at THEN
  DELETE FROM group_rate_limit_states WHERE group_id=NEW.id;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER group_rate_limit_policy AFTER UPDATE OF rate_limit_monitor,status,deleted_at ON groups
 FOR EACH ROW EXECUTE FUNCTION group_rate_limit_policy_changed();

-- Lock policy rows first in stable order, then the account. This serializes
-- concurrent errors and fences config edits without lost increments or stale holds.
CREATE FUNCTION record_group_rate_limit_429(aid bigint)
RETURNS TABLE(blocked_until timestamptz,is_permanent boolean) LANGUAGE plpgsql AS $$
DECLARE policyrow record; s group_rate_limit_states%ROWTYPE; hits timestamptz[]; stamp timestamptz := clock_timestamp();
DECLARE lim integer; pause integer;
BEGIN
 PERFORM g.id FROM groups g JOIN account_groups ag ON ag.group_id=g.id
 WHERE ag.account_id=aid AND g.deleted_at IS NULL AND g.status='active' AND g.rate_limit_monitor @> '{"enabled":true}'
 ORDER BY g.id FOR SHARE OF g;
 IF FOUND THEN
  PERFORM id FROM accounts WHERE id=aid AND deleted_at IS NULL FOR UPDATE;
  IF FOUND THEN
   FOR policyrow IN SELECT g.id,g.rate_limit_monitor AS policy FROM groups g JOIN account_groups ag ON ag.group_id=g.id
    WHERE ag.account_id=aid AND g.deleted_at IS NULL AND g.status='active' AND g.rate_limit_monitor @> '{"enabled":true}' ORDER BY g.id LOOP
    lim := (policyrow.policy->>'threshold')::int; pause := (policyrow.policy->>'pause_minutes')::int;
    SELECT * INTO s FROM group_rate_limit_states WHERE account_id=aid AND group_id=policyrow.id;
    SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO hits FROM
     (SELECT t FROM unnest(s.events) t WHERE t>stamp-make_interval(mins=>(policyrow.policy->>'window_minutes')::int) ORDER BY t DESC LIMIT lim-1) recent;
    hits := array_append(hits,stamp);
    IF NOT coalesce(s.permanent,false) AND (s.paused_until IS NULL OR s.paused_until<=stamp) AND cardinality(hits)>=lim THEN
     IF pause<>0 THEN s.triggered_at:=stamp; END IF;
     IF pause=-1 THEN s.permanent:=true;
     ELSIF pause>0 THEN s.paused_until:=stamp+make_interval(mins=>pause); END IF;
    END IF;
    INSERT INTO group_rate_limit_states(account_id,group_id,events,last_error_at,triggered_at,paused_until,permanent)
     VALUES(aid,policyrow.id,hits,stamp,s.triggered_at,s.paused_until,coalesce(s.permanent,false))
     ON CONFLICT(account_id,group_id) DO UPDATE SET events=excluded.events,last_error_at=excluded.last_error_at,
      triggered_at=excluded.triggered_at,paused_until=excluded.paused_until,permanent=excluded.permanent;
   END LOOP;
  END IF;
 END IF;
 RETURN QUERY SELECT a.rate_limit_monitor_until,a.rate_limit_monitor_permanent FROM accounts a WHERE a.id=aid;
END $$;
