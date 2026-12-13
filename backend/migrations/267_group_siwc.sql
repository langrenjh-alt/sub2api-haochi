-- 267_group_siwc.sql
-- Group-level Sign in with ChatGPT (SIWC) switch.
--
-- When enabled, openai/oauth (ChatGPT) accounts in the group are routed to the
-- SIWC Responses endpoint (api.openai.com/v1/responses) using their per-account
-- SIWC token set instead of the ChatGPT Codex backend. Accounts in the group
-- without a valid SIWC authorization are not scheduled for that group.
--
-- Default false keeps every existing group on the Codex path.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS siwc_enabled BOOLEAN NOT NULL DEFAULT false;
