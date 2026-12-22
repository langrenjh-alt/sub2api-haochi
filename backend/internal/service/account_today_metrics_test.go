package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/stretchr/testify/require"
)

type accountMetricsStub struct {
	upstreamErrorUsageLogRepoStub
	usageErr, monitorErr error
	ids                  []int64
	day, cutoff          time.Time
	reads, monitorReads  int
}

func (r *accountMetricsStub) GetAccountDayUsageBatch(_ context.Context, ids []int64, day, cutoff time.Time) (map[int64]usagestats.AccountDayUsage, error) {
	r.ids, r.day, r.cutoff = ids, day, cutoff
	r.reads++
	tps, cache := 27.4, 0.0
	last, tail := cutoff.Add(-time.Second), 152.5
	return map[int64]usagestats.AccountDayUsage{
		1: {AccountStats: usagestats.AccountStats{Requests: 8, Tokens: 163, Cost: 1.25},
			AverageTPS: &tps, CacheHitPct: &cache, SuccessesToday: 7, Successes5m: 2,
			StallTotal10m: 6, StallHits10m: 2, StallLastAt: &last, StallMedianTailMs: &tail},
		2: {AccountStats: usagestats.AccountStats{Requests: 2}, SuccessesToday: 2},
	}, r.usageErr
}

func (r *accountMetricsStub) GetAccountDayErrorsBatch(_ context.Context, ids []int64, day, cutoff time.Time) (map[int64]usagestats.AccountDayErrors, error) {
	r.monitorReads++
	if !day.Equal(r.day) || !cutoff.Equal(r.cutoff) || len(ids) != len(r.ids) {
		return nil, errors.New("mismatched query windows")
	}
	return map[int64]usagestats.AccountDayErrors{
		1: {Upstream: 5, Failed5m: 1, FailedToday: 3},
		3: {Upstream: 2, Failed5m: 2, FailedToday: 2},
	}, r.monitorErr
}

func TestAccountTodayMetricsBatch(t *testing.T) {
	repo := &accountMetricsStub{}
	svc := &AccountUsageService{usageLogRepo: repo, opsMonitoring: opsMonitoringStatusStub(true)}
	out, err := svc.GetTodayStatsBatch(context.Background(), []int64{1, 1, -1, 0, 2, 3, 4})
	require.NoError(t, err)
	require.Equal(t, []int64{1, 2, 3, 4}, repo.ids)
	require.Equal(t, timezone.StartOfDay(repo.cutoff), repo.day)
	require.Equal(t, 1, repo.reads)
	require.Equal(t, 1, repo.monitorReads)
	require.Zero(t, repo.batchCalls)
	require.Len(t, out, 4)
	require.Equal(t, int64(8), out[1].Requests)
	require.Equal(t, 1.25, out[1].Cost)
	require.Equal(t, int64(5), *out[1].UpstreamErrors)
	require.Equal(t, 27.4, *out[1].Metrics.AverageTPS)
	sample := out[1].Metrics.Stall10m
	require.NotNil(t, sample)
	require.Equal(t, int64(6), sample.Total)
	require.Equal(t, int64(2), sample.Hits)
	require.Equal(t, 152.5, *sample.MedianTailMs)
	require.Equal(t, repo.cutoff.Add(-time.Second), *sample.LastAt)
	require.Nil(t, out[2].Metrics.Stall10m)
	require.Zero(t, *out[1].Metrics.CacheHitPct)
	require.Equal(t, &AccountErrorSample{Failed: 1, Total: 3}, out[1].Metrics.Errors5m)
	require.Equal(t, &AccountErrorSample{Failed: 3, Total: 10}, out[1].Metrics.ErrorsToday)
	require.Equal(t, &AccountErrorSample{Failed: 0, Total: 2}, out[2].Metrics.ErrorsToday)
	require.Nil(t, out[2].Metrics.Errors5m)
	require.Equal(t, &AccountErrorSample{Failed: 2, Total: 2}, out[3].Metrics.Errors5m)
	require.Nil(t, out[3].Metrics.AverageTPS)
	require.Nil(t, out[4].Metrics.ErrorsToday)
	require.Nil(t, out[4].Metrics.CacheHitPct)
}

func TestAccountTodayMetricsMissingMonitoring(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		repo := &accountMetricsStub{monitorErr: errors.New("not available")}
		svc := &AccountUsageService{usageLogRepo: repo, opsMonitoring: opsMonitoringStatusStub(enabled)}
		out, err := svc.GetTodayStatsBatch(context.Background(), []int64{1})
		require.NoError(t, err)
		require.Equal(t, enabled, repo.monitorReads == 1)
		require.Nil(t, out[1].UpstreamErrors)
		require.Nil(t, out[1].Metrics.Errors5m)
		require.Nil(t, out[1].Metrics.ErrorsToday)
		require.Equal(t, 27.4, *out[1].Metrics.AverageTPS)
	}
}

func TestAccountTodayMetricsFallback(t *testing.T) {
	repo := &accountMetricsStub{usageErr: errors.New("schema unavailable")}
	repo.windowStats = map[int64]*usagestats.AccountStats{1: {Requests: 9}}
	svc := &AccountUsageService{usageLogRepo: repo, opsMonitoring: opsMonitoringStatusStub(true)}
	out, err := svc.GetTodayStatsBatch(context.Background(), []int64{1})
	require.NoError(t, err)
	require.Equal(t, int64(9), out[1].Requests)
	require.Nil(t, out[1].Metrics)
	require.Zero(t, repo.monitorReads)
	require.Equal(t, 1, repo.batchCalls)
}
