-- Readiness is independent of administrator status. Existing rows retain the
-- empty legacy value: do not probe, disable, or detach existing proxy users.
ALTER TABLE proxies ADD COLUMN IF NOT EXISTS readiness_status VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE proxies ADD COLUMN IF NOT EXISTS readiness_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE proxies ADD COLUMN IF NOT EXISTS readiness_next_check_at TIMESTAMPTZ;
ALTER TABLE proxies ADD COLUMN IF NOT EXISTS readiness_last_error VARCHAR(64) NOT NULL DEFAULT '';
ALTER TABLE proxies ADD COLUMN IF NOT EXISTS readiness_ready_at TIMESTAMPTZ;

ALTER TABLE proxies DROP CONSTRAINT IF EXISTS proxies_readiness_status_check;
ALTER TABLE proxies ADD CONSTRAINT proxies_readiness_status_check
 CHECK (readiness_status IN ('','pending','ready') AND readiness_attempts >= 0);
CREATE INDEX IF NOT EXISTS idx_proxies_readiness_due
 ON proxies(readiness_next_check_at,id)
 WHERE deleted_at IS NULL AND kind='local_ipv6' AND status='active' AND readiness_status='pending';

CREATE OR REPLACE FUNCTION enforce_account_proxy_readiness() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE p_kind text; p_readiness text;
BEGIN
 IF NEW.proxy_id IS NULL THEN RETURN NEW; END IF;
 IF TG_OP='UPDATE' AND NEW.proxy_id IS NOT DISTINCT FROM OLD.proxy_id THEN RETURN NEW; END IF;
 -- Serialize with proxy edits and readiness transitions; unchanged bindings are
 -- deliberately exempt so existing account accounting/credential writes work.
 SELECT kind,readiness_status INTO p_kind,p_readiness
 FROM proxies WHERE id=NEW.proxy_id FOR SHARE;
 IF p_kind='local_ipv6' AND p_readiness NOT IN ('','ready') THEN
  RAISE EXCEPTION USING ERRCODE='23514',CONSTRAINT='accounts_proxy_readiness_check',
   MESSAGE='local IPv6 proxy is not ready for assignment';
 END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS accounts_proxy_readiness_guard ON accounts;
CREATE TRIGGER accounts_proxy_readiness_guard
 BEFORE INSERT OR UPDATE OF proxy_id ON accounts
 FOR EACH ROW EXECUTE FUNCTION enforce_account_proxy_readiness();

CREATE OR REPLACE FUNCTION reset_local_ipv6_readiness() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.kind <> 'local_ipv6' THEN RETURN NEW; END IF;
 IF TG_OP='INSERT' THEN
  NEW.readiness_status='pending'; NEW.readiness_attempts=0;
  NEW.readiness_next_check_at=clock_timestamp(); NEW.readiness_last_error=''; NEW.readiness_ready_at=NULL;
 ELSIF OLD.kind <> 'local_ipv6' OR NEW.local_ipv6_address IS DISTINCT FROM OLD.local_ipv6_address OR NEW.local_ipv6_id IS DISTINCT FROM OLD.local_ipv6_id THEN
  IF EXISTS(SELECT 1 FROM accounts WHERE proxy_id=OLD.id AND deleted_at IS NULL) THEN
   RAISE EXCEPTION USING ERRCODE='23514',CONSTRAINT='proxies_local_ipv6_bound_address_check',
    MESSAGE='bound local IPv6 address cannot be changed';
  END IF;
  NEW.readiness_status='pending'; NEW.readiness_attempts=0;
  NEW.readiness_next_check_at=clock_timestamp(); NEW.readiness_last_error=''; NEW.readiness_ready_at=NULL;
 ELSIF NEW.status IS DISTINCT FROM OLD.status AND NEW.readiness_status='pending' THEN
  NEW.readiness_next_check_at=clock_timestamp(); NEW.readiness_last_error='';
 END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS proxies_local_ipv6_readiness_reset ON proxies;
CREATE TRIGGER proxies_local_ipv6_readiness_reset
 BEFORE INSERT OR UPDATE OF kind,local_ipv6_address,local_ipv6_id,status ON proxies
 FOR EACH ROW EXECUTE FUNCTION reset_local_ipv6_readiness();
