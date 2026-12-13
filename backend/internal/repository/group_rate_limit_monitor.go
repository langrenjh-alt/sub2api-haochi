package repository

import (
	"context"
	"database/sql"
	"time"

	dbaccount "github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/ent/predicate"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func manualSchedulingPointer(value bool) *bool { return &value }

func rateLimitMonitorAvailable() predicate.Account {
	return dbaccount.And(dbaccount.RateLimitMonitorPermanentEQ(false), dbaccount.Or(dbaccount.RateLimitMonitorUntilIsNil(), dbaccount.RateLimitMonitorUntilLTE(time.Now())))
}
func (r *accountRepository) RecordGroup429(ctx context.Context, id int64) (*time.Time, bool, error) {
	rows, err := r.sql.QueryContext(ctx, `SELECT blocked_until,is_permanent FROM record_group_rate_limit_429($1)`, id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var until sql.NullTime
	var forever bool
	if rows.Next() {
		if err = rows.Scan(&until, &forever); err != nil {
			return nil, false, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	if err = rows.Close(); err != nil {
		return nil, false, err
	}
	if forever || (until.Valid && until.Time.After(time.Now())) {
		r.syncSchedulerAccountSnapshot(ctx, id)
	}
	if until.Valid {
		return &until.Time, forever, nil
	}
	return nil, forever, nil
}
func (r *accountRepository) ResetRateLimitMonitor(ctx context.Context, id int64) error {
	// Row-lock order matches record_group_rate_limit_429; only monitor-owned
	// counters/holds are reset. Manual scheduling and other cooldowns stay intact.
	_, err := r.sql.ExecContext(ctx, `SELECT reset_group_rate_limit_429($1)`, id)
	if err == nil {
		r.syncSchedulerAccountSnapshot(ctx, id)
	}
	return err
}
func (r *accountRepository) RateLimitMonitorStates(ctx context.Context, ids []int64) (map[int64][]service.RateLimitMonitorState, error) {
	out := make(map[int64][]service.RateLimitMonitorState)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT ag.account_id,g.id,g.name,
 (g.rate_limit_monitor->>'window_minutes')::int,(g.rate_limit_monitor->>'threshold')::int,(g.rate_limit_monitor->>'pause_minutes')::int,
 (SELECT count(*) FROM unnest(s.events) t WHERE t>now()-make_interval(mins=>(g.rate_limit_monitor->>'window_minutes')::int)),
 s.last_error_at,s.triggered_at,s.paused_until,coalesce(s.permanent,false)
 FROM account_groups ag JOIN groups g ON g.id=ag.group_id
 LEFT JOIN group_rate_limit_states s ON s.account_id=ag.account_id AND s.group_id=g.id
 WHERE ag.account_id=ANY($1) AND g.deleted_at IS NULL AND g.status='active' AND g.rate_limit_monitor @> '{"enabled":true}'
 ORDER BY ag.account_id,g.id`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s service.RateLimitMonitorState
		if err = rows.Scan(&id, &s.GroupID, &s.GroupName, &s.WindowMinutes, &s.Threshold, &s.PauseMinutes, &s.Count, &s.LastErrorAt, &s.TriggeredAt, &s.PausedUntil, &s.Permanent); err != nil {
			return nil, err
		}
		out[id] = append(out[id], s)
	}
	return out, rows.Err()
}
