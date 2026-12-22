package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Shared by the rolling dashboard and the independent hold decision. Keep the
// usage fields unqualified so each caller can constrain its own time window.
const stallCandidateSQL = `image_count = 0 AND image_output_tokens = 0
             AND output_tokens >= 200 AND COALESCE(billing_mode, '') <> 'image' AND model LIKE 'gpt-%'`
const stallDurationSQL = `CASE usage_settlement->>'status'
               WHEN 'pending' THEN NULL
               WHEN 'aggregate' THEN CASE WHEN usage_settlement->>'duration_ms' ~ '^[0-9]{1,18}$'
                   THEN (usage_settlement->>'duration_ms')::float8 END
               ELSE duration_ms
           END`
const stallValidSQL = `first_token_ms > 0 AND first_token_ms <= elapsed_ms`
const stallHitSQL = `first_token_ms >= 10000 AND first_token_ms >= elapsed_ms * 0.90
             AND elapsed_ms - first_token_ms BETWEEN 0 AND 1000`

// The two rolling windows can extend into yesterday, but billing must not.
// Keep one indexed usage scan. Only aggregate the small set of matching
// tails before computing its median, to avoid sorting a full day of traffic.
const accountDayUsageSQL = `
WITH samples AS (
    SELECT account_id, created_at, created_at >= $2 AS today, request_type,
           input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens,
           account_stats_cost, total_cost, account_rate_multiplier, actual_cost,
           image_count, image_output_tokens, billing_mode, first_token_ms,
           created_at >= $9 AND group_id = 2 AND request_type IN ($6,$7)
             AND ` + stallCandidateSQL + ` AS candidate,
           ` + stallDurationSQL + ` AS elapsed_ms
    FROM usage_logs
    WHERE account_id = ANY($1) AND created_at >= LEAST($2::timestamptz, $9::timestamptz)
      AND created_at < $4
), classified AS (
    SELECT *, candidate AND ` + stallValidSQL + ` AS eligible,
           candidate AND ` + stallHitSQL + ` AS stalled
    FROM samples
), per_account AS (
SELECT account_id,
       COUNT(*) FILTER (WHERE today) AS requests,
       COALESCE(SUM(input_tokens + output_tokens + cache_creation_tokens + cache_read_tokens) FILTER (WHERE today), 0) AS tokens,
       COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)) FILTER (WHERE today), 0) AS cost,
       COALESCE(SUM(total_cost) FILTER (WHERE today), 0) AS standard_cost,
       COALESCE(SUM(actual_cost) FILTER (WHERE today), 0) AS user_cost,
       AVG(output_tokens * 1000::float8 / NULLIF(elapsed_ms, 0)) FILTER (
           WHERE today AND output_tokens > 0 AND elapsed_ms > 0
             AND request_type IN ($5, $6, $7) AND image_count = 0 AND image_output_tokens = 0
             AND COALESCE(billing_mode, '') <> 'image') AS avg_tps,
       100::float8 * SUM(cache_read_tokens) FILTER (WHERE today AND request_type <> $8)
           / NULLIF(SUM(input_tokens + cache_creation_tokens + cache_read_tokens)
                    FILTER (WHERE today AND request_type <> $8), 0) AS cache_pct,
       COUNT(*) FILTER (WHERE created_at >= $3 AND request_type <> $8) AS successes_5m,
       COUNT(*) FILTER (WHERE today AND request_type <> $8) AS successes_today,
       COUNT(*) FILTER (WHERE eligible) AS stall_total,
       MAX(created_at) FILTER (WHERE stalled) AS stall_last_at,
       array_agg(elapsed_ms - first_token_ms) FILTER (WHERE stalled) AS tails
FROM classified
GROUP BY account_id
)
SELECT account_id, requests, tokens, cost, standard_cost, user_cost, avg_tps, cache_pct,
       successes_5m, successes_today, stall_total, COALESCE(cardinality(tails),0), stall_last_at,
       (SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY t) FROM unnest(tails) AS hit(t))
FROM per_account`

func (r *usageLogRepository) GetAccountDayUsageBatch(ctx context.Context, ids []int64, day, asOf time.Time) (map[int64]usagestats.AccountDayUsage, error) {
	result := make(map[int64]usagestats.AccountDayUsage, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := r.sql.QueryContext(ctx, accountDayUsageSQL, pq.Array(ids), day, asOf.Add(-5*time.Minute), asOf,
		service.RequestTypeSync, service.RequestTypeStream, service.RequestTypeWSV2, service.RequestTypeCyberBlocked, asOf.Add(-10*time.Minute))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u usagestats.AccountDayUsage
		if err := rows.Scan(&id, &u.Requests, &u.Tokens, &u.Cost, &u.StandardCost, &u.UserCost,
			&u.AverageTPS, &u.CacheHitPct, &u.Successes5m, &u.SuccessesToday,
			&u.StallTotal10m, &u.StallHits10m, &u.StallLastAt, &u.StallMedianTailMs); err != nil {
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
