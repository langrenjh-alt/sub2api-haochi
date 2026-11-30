-- Opt-in only: upgrades do not change any existing account egress.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS ip_rotation jsonb NOT NULL DEFAULT
 '{"enabled":false,"interval_minutes":30,"strategy":"random"}';
ALTER TABLE groups ADD CONSTRAINT groups_ip_rotation_policy CHECK (
 jsonb_typeof(ip_rotation)='object'
 AND jsonb_typeof(ip_rotation->'enabled')='boolean'
 AND jsonb_typeof(ip_rotation->'interval_minutes')='number'
 AND (ip_rotation->>'interval_minutes')::numeric BETWEEN 1 AND 10080
 AND (ip_rotation->>'interval_minutes')::numeric=trunc((ip_rotation->>'interval_minutes')::numeric)
 AND ip_rotation->>'strategy' IN ('random','least_used')
 AND ip_rotation ?& ARRAY['enabled','interval_minutes','strategy']);

-- One durable schedule per account prevents duplicate rotation across groups
-- and application replicas. The worker resolves shortest interval, then ID.
CREATE TABLE IF NOT EXISTS group_ip_rotation_jobs (
 account_id bigint PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
 group_id bigint NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
 policy jsonb NOT NULL,
 next_at timestamptz NOT NULL,
 FOREIGN KEY(account_id,group_id) REFERENCES account_groups(account_id,group_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS group_ip_rotation_jobs_due ON group_ip_rotation_jobs(next_at,account_id);
CREATE INDEX IF NOT EXISTS groups_ip_rotation_enabled ON groups(id)
 WHERE deleted_at IS NULL AND status='active' AND ip_rotation @> '{"enabled":true}';
