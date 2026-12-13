-- The public scheduling switch is also used by external capacity consumers.
-- Save its pre-hold value instead of assuming that every paused account was on.
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS rate_limit_monitor_saved_schedulable boolean;
CREATE INDEX IF NOT EXISTS accounts_group429_restore_due
 ON accounts(rate_limit_monitor_until,id)
 WHERE rate_limit_monitor_saved_schedulable IS NOT NULL AND NOT rate_limit_monitor_permanent;

CREATE OR REPLACE FUNCTION refresh_group_rate_limit_hold(aid bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE deadline timestamptz; forever boolean; held boolean; previous_mode text;
BEGIN
 PERFORM id FROM accounts WHERE id=aid FOR UPDATE;
 SELECT max(paused_until),coalesce(bool_or(permanent),false) INTO deadline,forever
 FROM group_rate_limit_states WHERE account_id=aid;
 held := forever OR coalesce(deadline>clock_timestamp(),false);
 previous_mode := current_setting('sub2api.group429_internal',true);
 PERFORM set_config('sub2api.group429_internal','on',true);
 UPDATE accounts SET
  rate_limit_monitor_until=deadline,
  rate_limit_monitor_permanent=forever,
  schedulable=CASE WHEN held THEN false
   WHEN rate_limit_monitor_saved_schedulable IS NOT NULL THEN rate_limit_monitor_saved_schedulable AND status='active'
   ELSE schedulable END,
  rate_limit_monitor_saved_schedulable=CASE WHEN held THEN coalesce(rate_limit_monitor_saved_schedulable,schedulable) ELSE NULL END
 WHERE id=aid AND (
  rate_limit_monitor_until IS DISTINCT FROM deadline OR rate_limit_monitor_permanent IS DISTINCT FROM forever OR
  (held AND (schedulable OR rate_limit_monitor_saved_schedulable IS NULL)) OR
  (NOT held AND rate_limit_monitor_saved_schedulable IS NOT NULL));
 IF FOUND THEN
  INSERT INTO scheduler_outbox(event_type,account_id) VALUES ('account_changed',aid);
 END IF;
 PERFORM set_config('sub2api.group429_internal',coalesce(previous_mode,''),true);
END $$;

-- Metadata/credential refreshes sometimes write the unchanged schedulable value.
-- Such no-op writes must not erase the saved pre-pause state. An attempted
-- enable during a hold stays off; use the dedicated 429 reset to release it.
CREATE OR REPLACE FUNCTION group429_schedulable_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF current_setting('sub2api.group429_internal',true)='on' THEN RETURN NEW; END IF;
 IF NEW.rate_limit_monitor_permanent OR coalesce(NEW.rate_limit_monitor_until>clock_timestamp(),false) THEN
  NEW.rate_limit_monitor_saved_schedulable := CASE WHEN NEW.status<>'active' THEN false ELSE OLD.rate_limit_monitor_saved_schedulable END;
  NEW.schedulable := false;
 ELSIF OLD.rate_limit_monitor_saved_schedulable IS NOT NULL THEN
  -- An explicit switch change after expiry wins over the pending timer.
  IF NEW.schedulable IS DISTINCT FROM OLD.schedulable THEN
   NEW.rate_limit_monitor_saved_schedulable := NULL;
  END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS group429_schedulable_guard ON accounts;
CREATE TRIGGER group429_schedulable_guard BEFORE UPDATE OF schedulable,status ON accounts
 FOR EACH ROW EXECUTE FUNCTION group429_schedulable_guard();

-- A small dedicated worker calls this every second, including when no new
-- gateway requests arrive. The state survives application/worker restarts.
CREATE OR REPLACE FUNCTION expire_group_rate_limit_429() RETURNS integer LANGUAGE plpgsql AS $$
DECLARE aid bigint; restored integer := 0;
BEGIN
 IF NOT pg_try_advisory_xact_lock(782617742503::bigint) THEN RETURN 0; END IF;
 FOR aid IN SELECT id FROM accounts
  WHERE rate_limit_monitor_saved_schedulable IS NOT NULL AND NOT rate_limit_monitor_permanent
   AND (rate_limit_monitor_until IS NULL OR rate_limit_monitor_until<=clock_timestamp())
  ORDER BY id LIMIT 500 FOR UPDATE SKIP LOCKED LOOP
  PERFORM refresh_group_rate_limit_hold(aid);
  restored := restored+1;
 END LOOP;
 RETURN restored;
END $$;

-- Upgrade any currently active holds, retaining the actual old switch value.
DO $$ DECLARE aid bigint; BEGIN
 FOR aid IN SELECT id FROM accounts WHERE deleted_at IS NULL AND
  (rate_limit_monitor_permanent OR rate_limit_monitor_until>clock_timestamp()) ORDER BY id LOOP
  PERFORM refresh_group_rate_limit_hold(aid);
 END LOOP;
END $$;
