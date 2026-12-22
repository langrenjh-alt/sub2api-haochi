package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Use the original 9L9 account record. Refreshing credentials, editing a group
// or resuming scheduling must not restart the grace period.
func (r *accountRepository) Team5xGuardCreatedAt(ctx context.Context, ids []int64) (map[int64]time.Time, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT id, created_at FROM accounts
		WHERE id = ANY($1) AND deleted_at IS NULL`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	created := make(map[int64]time.Time, len(ids))
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		created[id] = at
	}
	return created, rows.Err()
}

// Recheck the rule at the write boundary. Percent is the configured threshold,
// and an observation exactly on that threshold is not a hit.
func validTeam5xGuardHit(p service.Team5xGuardPolicy, h service.Team5xGuardHit, now time.Time) bool {
	if !p.Enabled || (p.Revision == 0 && p != service.DefaultTeam5xGuardPolicy()) ||
		h.AccountID <= 0 || h.Epoch == "" || h.Failures <= 0 || h.Requests < h.Failures ||
		h.LastFailure.IsZero() || h.LastFailure.After(now) {
		return false
	}
	recent := p.RecentSeconds
	switch h.Rule {
	case "burst":
		if !p.BurstEnabled || h.WindowSeconds != p.BurstSeconds || h.Percent != p.BurstPercent || h.Failures < p.BurstMin429 {
			return false
		}
		recent = p.BurstSeconds
	case "sustained":
		if !p.SustainedEnabled || h.WindowSeconds != p.SustainedSeconds || h.Percent != p.SustainedPercent || h.Requests < p.SustainedMinRequests {
			return false
		}
	default:
		return false
	}
	return now.Sub(h.LastFailure) < time.Duration(recent)*time.Second &&
		int64(h.Failures)*100 > int64(h.Requests)*int64(h.Percent)
}

// The settings CAS takes FOR SHARE on the group. FOR UPDATE also fences the
// first policy insert, when there is no settings row to lock. Lock the live
// membership and account before checking for other groups in a fresh snapshot.
const lockTeam5xGuardSQL = `
SELECT a.id FROM groups g
JOIN account_groups ag ON ag.group_id=g.id
JOIN accounts a ON a.id=ag.account_id
WHERE g.id=2 AND lower(btrim(g.name))='team5x' AND g.platform='openai'
  AND g.status='active' AND g.deleted_at IS NULL AND a.id=$1
FOR UPDATE OF g, a FOR KEY SHARE OF ag`

// Never seed or replace the legacy monitor's rolling events. Its existing
// AFTER trigger recomputes effective scheduling and writes the transactional
// account_changed outbox event. An expired/reset hold cannot be replayed by a
// late response from the previous window, even if its state row was deleted.
const pauseTeam5xGuardSQL = `
WITH held AS (
 INSERT INTO group_rate_limit_states AS s
   (account_id, group_id, last_error_at, triggered_at, paused_until)
 SELECT a.id, 2, $3::timestamptz, statement_timestamp(),
        statement_timestamp() + make_interval(mins => $4)
 FROM accounts a
 LEFT JOIN settings cfg ON cfg.key=$5
 WHERE a.id=$1 AND a.platform='openai' AND a.type='oauth' AND a.parent_account_id IS NULL
   AND a.status='active' AND a.deleted_at IS NULL AND a.manual_schedulable AND a.schedulable
   AND NOT (a.auto_pause_on_expired AND a.expires_at IS NOT NULL AND a.expires_at<=statement_timestamp())
   AND NOT a.rate_limit_monitor_permanent
   AND (a.rate_limit_monitor_until IS NULL OR a.rate_limit_monitor_until < $3)
   AND COALESCE(a.extra->>'group_429_epoch', '0')=$2
   AND COALESCE(a.extra#>>'{team5x_429_guard,triggered_at}', '')=$9
   AND COALESCE((a.extra#>>'{team5x_429_guard,paused_until}')::timestamptz, '-infinity') < $3
   AND NOT EXISTS (SELECT 1 FROM account_groups x WHERE x.account_id=a.id AND x.group_id<>2)
   AND (NOT $10::boolean OR $3::timestamptz >= a.created_at + make_interval(secs => $11))
   AND CASE WHEN $6::boolean THEN cfg.key IS NULL
            ELSE ('{"new_account_grace_enabled":false}'::jsonb || cfg.value::jsonb)=$7::jsonb END
 ON CONFLICT (account_id, group_id) DO UPDATE SET
   last_error_at=GREATEST(s.last_error_at, EXCLUDED.last_error_at),
   triggered_at=EXCLUDED.triggered_at, paused_until=EXCLUDED.paused_until
 WHERE NOT s.permanent AND (s.paused_until IS NULL OR s.paused_until < EXCLUDED.last_error_at)
 RETURNING account_id, group_id, triggered_at, paused_until
)
UPDATE accounts a SET extra=COALESCE(a.extra, '{}'::jsonb) ||
 jsonb_build_object('team5x_429_guard', $8::jsonb || jsonb_build_object(
  'group_id', h.group_id, 'triggered_at', h.triggered_at, 'paused_until', h.paused_until))
FROM held h WHERE a.id=h.account_id`

func (r *accountRepository) PauseTeam5xGuard(ctx context.Context, p service.Team5xGuardPolicy, h service.Team5xGuardHit) (bool, error) {
	if err := p.Validate(); err != nil {
		return false, err
	}
	if !validTeam5xGuardHit(p, h, time.Now()) {
		return false, nil
	}
	policy, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	reason, err := json.Marshal(map[string]any{
		"rule": h.Rule, "requests": h.Requests, "failures": h.Failures,
		"window_seconds": h.WindowSeconds, "percent": h.Percent,
	})
	if err != nil {
		return false, err
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	rows, err := client.QueryContext(ctx, lockTeam5xGuardSQL, h.AccountID)
	if err != nil {
		return false, err
	}
	locked := rows.Next()
	if err := rows.Close(); err != nil {
		return false, err
	}
	if err := rows.Err(); err != nil || !locked || !validTeam5xGuardHit(p, h, time.Now()) {
		return false, err
	}
	result, err := client.ExecContext(ctx, pauseTeam5xGuardSQL, h.AccountID, h.Epoch, h.LastFailure,
		p.PauseMinutes, service.Team5xGuardSettingKey, p.Revision == 0, string(policy), string(reason), h.TriggeredAt,
		p.NewAccountGraceEnabled, service.Team5xNewAccountGrace.Seconds())
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, h.AccountID)
	return true, nil
}
