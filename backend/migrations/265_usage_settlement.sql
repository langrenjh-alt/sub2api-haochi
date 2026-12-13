-- Display-only metadata; old binaries and historical records remain compatible.
ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS usage_settlement jsonb;
