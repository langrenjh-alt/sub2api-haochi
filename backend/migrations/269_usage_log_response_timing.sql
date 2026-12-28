-- Existing logs have no separate response/text timings. Keep both unknown.
SET LOCAL lock_timeout = '3s';
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS first_response_ms INTEGER,
    ADD COLUMN IF NOT EXISTS first_text_ms INTEGER;
