package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Keep the original today columns and the two windows in one scan. The
// rolling five minutes can extend into yesterday, but billing must not.
const accountDayUsageSQL = `
SELECT account_id,
       COUNT(*) FILTER (WHERE today),
       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens) FILTER (WHERE today), 0),
       COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)) FILTER (WHERE today), 0),
       COALESCE(SUM(total_cost) FILTER (WHERE today), 0),
       COALESCE(SUM(actual_cost) FILTER (WHERE today), 0),
       AVG(output_tokens * 1000::float8 / NULLIF(elapsed_ms, 0)) FILTER (
           WHERE today AND output_tokens > 0 AND elapsed_ms > 0
             AND request_type IN ($5, $6, $7) AND image_count = 0 AND image_output_tokens = 0
             AND COALESCE(billing_mode, '') <> 'image'),
       100::float8 * SUM(cache_read_tokens) FILTER (WHERE today AND request_type <> $8)
           / NULLIF(SUM(input_tokens + cache_creation_tokens + cache_read_tokens)
                    FILTER (WHERE today AND request_type <> $8), 0),
       COUNT(*) FILTER (WHERE created_at >= $3 AND request_type <> $8),
       COUNT(*) FILTER (WHERE today AND request_type <> $8)
FROM (
    SELECT account_id, created_at, created_at >= $2 AS today, request_type,
           input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens,
           account_stats_cost, total_cost, account_rate_multiplier, actual_cost,
           image_count, image_output_tokens, billing_mode,
           CASE usage_settlement->>'status'
               WHEN 'pending' THEN NULL
               WHEN 'aggregate' THEN CASE WHEN usage_settlement->>'duration_ms' ~ '^[0-9]{1,18}$'
                   THEN (usage_settlement->>'duration_ms')::float8 END
               ELSE duration_ms
           END AS elapsed_ms
    FROM usage_logs
    WHERE account_id = ANY($1) AND created_at >= LEAST($2::timestamptz, $3::timestamptz)
      AND created_at < $4
) u
GROUP BY account_id`

func (r *usageLogRepository) GetAccountDayUsageBatch(ctx context.Context, ids []int64, day, asOf time.Time) (map[int64]usagestats.AccountDayUsage, error) {
	result := make(map[int64]usagestats.AccountDayUsage, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.sql.QueryContext(ctx, accountDayUsageSQL, pq.Array(ids), day, asOf.Add(-5*time.Minute), asOf,
		service.RequestTypeSync, service.RequestTypeStream, service.RequestTypeWSV2, service.RequestTypeCyberBlocked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u usagestats.AccountDayUsage
		if err := rows.Scan(&id, &u.Requests, &u.Tokens, &u.Cost, &u.StandardCost, &u.UserCost,
			&u.AverageTPS, &u.CacheHitPct, &u.Successes5m, &u.SuccessesToday); err != nil {
			return nil, err
		}
		result[id] = u
	}
	return result, rows.Err()
}

// Keep upstream_errors compatible with the existing column (including
// recovered requests), but count only final provider failures for the rates.
// A missing request ID must not collapse all legacy failures into one.
const accountDayErrorsSQL = `
SELECT account_id,
       COUNT(*) FILTER (WHERE created_at >= $2),
       COUNT(DISTINCT failure_id) FILTER (WHERE created_at >= $3),
       COUNT(DISTINCT failure_id) FILTER (WHERE created_at >= $2)
FROM (
    SELECT account_id, created_at,
           CASE WHEN status_code >= 400 AND NOT is_count_tokens
                THEN COALESCE(NULLIF(request_id, ''), 'log:' || id::text)
           END AS failure_id
    FROM ops_error_logs
    WHERE account_id = ANY($1) AND created_at >= LEAST($2::timestamptz, $3::timestamptz)
      AND created_at < $4 AND ` + accountUpstreamErrorPredicate + `
) e
GROUP BY account_id`

func (r *usageLogRepository) GetAccountDayErrorsBatch(ctx context.Context, ids []int64, day, asOf time.Time) (map[int64]usagestats.AccountDayErrors, error) {
	result := make(map[int64]usagestats.AccountDayErrors, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.sql.QueryContext(ctx, accountDayErrorsSQL, pq.Array(ids), day, asOf.Add(-5*time.Minute), asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var e usagestats.AccountDayErrors
		if err := rows.Scan(&id, &e.Upstream, &e.Failed5m, &e.FailedToday); err != nil {
			return nil, err
		}
		result[id] = e
	}
	return result, rows.Err()
}
