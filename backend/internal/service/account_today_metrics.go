package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
)

// Only the admin account list needs these aggregates. Both queries share a
// cutoff, even if the second query runs on the other side of midnight.
type accountTodayMetricsReader interface {
	GetAccountDayUsageBatch(ctx context.Context, ids []int64, day, asOf time.Time) (map[int64]usagestats.AccountDayUsage, error)
	GetAccountDayErrorsBatch(ctx context.Context, ids []int64, day, asOf time.Time) (map[int64]usagestats.AccountDayErrors, error)
}

type AccountMetrics struct {
	AverageTPS  *float64            `json:"avg_tps,omitempty"`
	CacheHitPct *float64            `json:"cache_hit_pct,omitempty"`
	Errors5m    *AccountErrorSample `json:"errors_5m,omitempty"`
	ErrorsToday *AccountErrorSample `json:"errors_today,omitempty"`
	Stall10m    *AccountStallSample `json:"stall_10m,omitempty"`
}

// Historical display TTFT is a proxy for visible text. These indicators are
// only for the admin list and never participate in account scheduling.
type AccountStallSample struct {
	Total        int64      `json:"total"`
	Hits         int64      `json:"hits"`
	LastAt       *time.Time `json:"last_at,omitempty"`
	MedianTailMs *float64   `json:"median_tail_ms,omitempty"`
}

type AccountErrorSample struct {
	Failed int64 `json:"failed"`
	Total  int64 `json:"total"`
}

func accountErrorSample(success, failed int64) *AccountErrorSample {
	if success+failed == 0 {
		return nil
	}
	return &AccountErrorSample{Failed: failed, Total: success + failed}
}

func (s *AccountUsageService) todayStatsWithMetrics(ctx context.Context, reader accountTodayMetricsReader, ids []int64, day, asOf time.Time) (map[int64]*WindowStats, error) {
	usage, err := reader.GetAccountDayUsageBatch(ctx, ids, day, asOf)
	if err != nil {
		return nil, err
	}
	var errorsByID map[int64]usagestats.AccountDayErrors
	if s.opsMonitoring != nil && s.opsMonitoring.IsMonitoringEnabled(ctx) {
		errorsByID, err = reader.GetAccountDayErrorsBatch(ctx, ids, day, asOf)
		if err != nil {
			// Do not turn missing telemetry into a misleading 0% failure rate.
			slog.Warn("account_today_upstream_errors_query_failed", "accounts", len(ids), "error", err)
			errorsByID = nil
		}
	}

	result := make(map[int64]*WindowStats, len(ids))
	for _, id := range ids {
		u := usage[id]
		row := windowStatsFromAccountStats(&u.AccountStats)
		row.Metrics = &AccountMetrics{AverageTPS: u.AverageTPS, CacheHitPct: u.CacheHitPct}
		if u.StallTotal10m > 0 {
			row.Metrics.Stall10m = &AccountStallSample{
				Total: u.StallTotal10m, Hits: u.StallHits10m, LastAt: u.StallLastAt, MedianTailMs: u.StallMedianTailMs,
			}
		}
		if errorsByID != nil {
			e := errorsByID[id]
			row.UpstreamErrors = &e.Upstream
			row.Metrics.Errors5m = accountErrorSample(u.Successes5m, e.Failed5m)
			row.Metrics.ErrorsToday = accountErrorSample(u.SuccessesToday, e.FailedToday)
		}
		result[id] = row
	}
	return result, nil
}
