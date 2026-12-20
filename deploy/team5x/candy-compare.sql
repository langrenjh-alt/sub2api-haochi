-- Install separately on 9L9. This observation table has no scheduling triggers,
-- business-table foreign keys, raw model responses, or authentication material.
BEGIN;
CREATE TABLE IF NOT EXISTS team5x_candy_observations (
    group_id bigint NOT NULL CHECK (group_id = 2),
    account_id bigint NOT NULL,
    model text NOT NULL CHECK (model = 'gpt-6.3-astra'),
    fp_at timestamptz NOT NULL,
    fp_status text NOT NULL CHECK (fp_status IN ('pass','fail','unknown')),
    fp_reason text NOT NULL CHECK (fp_reason ~ '^[a-z0-9_]{1,64}$'),
    started_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    status text NOT NULL DEFAULT 'running' CHECK (status IN ('running','pass','fail','unknown')),
    reason text NOT NULL DEFAULT 'pending' CHECK (reason ~ '^[a-z0-9_]{1,64}$'),
    latency_ms bigint CHECK (latency_ms >= 0),
    retry_until timestamptz,
    PRIMARY KEY (group_id, account_id, model, fp_at),
    CHECK ((status = 'running') = (finished_at IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS team5x_candy_inflight
    ON team5x_candy_observations (account_id) WHERE status = 'running';
CREATE INDEX IF NOT EXISTS team5x_candy_cooldown
    ON team5x_candy_observations (account_id, retry_until) WHERE retry_until IS NOT NULL;
CREATE INDEX IF NOT EXISTS team5x_candy_retention
    ON team5x_candy_observations (started_at);
COMMIT;
