CREATE INDEX IF NOT EXISTS usage_logs_usage_round ON usage_logs(user_id,api_key_id,account_id,model,(usage_settlement->>'round_id')) WHERE usage_settlement IS NOT NULL;
CREATE OR REPLACE FUNCTION sub_usage_round_lock() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.usage_settlement->>'round_id' IS NOT NULL AND pg_trigger_depth()=1 THEN
  PERFORM pg_advisory_xact_lock(hashtextextended(NEW.user_id::text||'/'||NEW.api_key_id::text||'/'||NEW.account_id::text||'/'||NEW.model||'/'||(NEW.usage_settlement->>'round_id'),71936));
 END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION sub_usage_round_reconcile() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE summary text;
BEGIN
 IF pg_trigger_depth()>1 OR NEW.usage_settlement->>'round_id' IS NULL THEN RETURN NEW; END IF;
 SELECT request_id INTO summary FROM usage_logs WHERE user_id=NEW.user_id AND api_key_id=NEW.api_key_id AND account_id=NEW.account_id AND model=NEW.model AND usage_settlement->>'round_id'=NEW.usage_settlement->>'round_id' AND usage_settlement->>'status'='aggregate' ORDER BY created_at,id LIMIT 1;
 IF summary IS NOT NULL THEN
  UPDATE usage_logs SET usage_settlement=usage_settlement || jsonb_build_object('status','settled','summary_request_id',summary) WHERE user_id=NEW.user_id AND api_key_id=NEW.api_key_id AND account_id=NEW.account_id AND model=NEW.model AND usage_settlement->>'round_id'=NEW.usage_settlement->>'round_id' AND usage_settlement->>'status' IN ('pending','unknown');
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS sub_round_lock ON usage_logs;
CREATE TRIGGER sub_round_lock BEFORE INSERT ON usage_logs FOR EACH ROW EXECUTE FUNCTION sub_usage_round_lock();
DROP TRIGGER IF EXISTS sub_round_reconcile ON usage_logs;
CREATE TRIGGER sub_round_reconcile AFTER INSERT OR UPDATE OF usage_settlement ON usage_logs FOR EACH ROW EXECUTE FUNCTION sub_usage_round_reconcile();

CREATE INDEX IF NOT EXISTS usage_logs_pending_round ON usage_logs(account_id,(usage_settlement->>'round_id')) WHERE usage_settlement->>'status'='pending';
