-- Existing proxies remain external. The privileged agent owns only the /128
-- addresses journaled in its separate persistent state.
ALTER TABLE proxies
    ADD COLUMN IF NOT EXISTS kind VARCHAR(20) NOT NULL DEFAULT 'external',
    ADD COLUMN IF NOT EXISTS local_ipv6_address VARCHAR(45) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS local_ipv6_id VARCHAR(32) NOT NULL DEFAULT '';

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'proxies_local_ipv6_identity_check') THEN
        ALTER TABLE proxies ADD CONSTRAINT proxies_local_ipv6_identity_check CHECK (
            (kind = 'external' AND local_ipv6_address = '' AND local_ipv6_id = '') OR
            (kind = 'local_ipv6' AND local_ipv6_address <> '' AND local_ipv6_id ~ '^[0-9a-f]{32}$'
             AND protocol = 'http' AND host IN ('127.0.0.1', '::1'))
        );
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS idx_proxies_local_ipv6_address
    ON proxies(local_ipv6_address) WHERE kind = 'local_ipv6' AND deleted_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_proxies_local_ipv6_id
    ON proxies(local_ipv6_id) WHERE kind = 'local_ipv6' AND deleted_at IS NULL;
