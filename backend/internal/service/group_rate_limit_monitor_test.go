package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type group429Repo struct {
	AccountRepository
	calls   int
	until   *time.Time
	forever bool
}

func (r *group429Repo) RecordGroup429(context.Context, int64) (*time.Time, bool, error) {
	r.calls++
	return r.until, r.forever, nil
}
func (r *group429Repo) RateLimitMonitorStates(context.Context, []int64) (map[int64][]RateLimitMonitorState, error) {
	return nil, nil
}
func (r *group429Repo) ResetRateLimitMonitor(context.Context, int64) error { return nil }

func TestGroup429ObserveIsIndependentOfPoolAndCustomFilters(t *testing.T) {
	for _, credentials := range []map[string]any{{"pool_mode": true}, {"custom_error_codes_enabled": true, "custom_error_codes": []any{float64(401)}}} {
		repo := &group429Repo{forever: true}
		svc := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
		a := &Account{ID: 1, Status: StatusActive, Schedulable: true, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: credentials}
		svc.observeLegacyGroup429(context.Background(), a, 429)
		require.Equal(t, 1, repo.calls)
		require.True(t, a.RateLimitMonitorPermanent)
		require.False(t, a.IsSchedulable())
	}
}
func TestGroup429NoDoubleCountButRetriesCount(t *testing.T) {
	repo := &group429Repo{}
	svc := NewRateLimitService(repo, nil, nil, nil, nil)
	a := &Account{ID: 1}
	ctx := svc.observeLegacyGroup429(context.Background(), a, 429)
	svc.observeLegacyGroup429(ctx, a, 429)
	require.Equal(t, 1, repo.calls)
	svc.observeLegacyGroup429(context.Background(), a, 429)
	require.Equal(t, 2, repo.calls)
	svc.observeLegacyGroup429(context.Background(), a, 503)
	require.Equal(t, 2, repo.calls)
}
func TestGroup429SchedulingIsIndependent(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Minute)
	future := now.Add(time.Minute)
	a := &Account{Status: StatusActive, Schedulable: true, RateLimitMonitorUntil: &future}
	require.False(t, a.IsSchedulable())
	require.False(t, a.IsSchedulableForModel("gpt-6.2-sol"))
	a.RateLimitMonitorUntil = &past
	require.True(t, a.IsSchedulable())
	a.RateLimitMonitorPermanent = true
	require.False(t, a.IsSchedulable())
	a.RateLimitMonitorPermanent = false
	a.Schedulable = false
	require.False(t, a.IsSchedulable())
	a.Schedulable = true
	a.FingerprintHoldCount = 1
	require.False(t, a.IsSchedulable())
	a.FingerprintHoldCount = 0
	a.RateLimitResetAt = &future
	require.False(t, a.IsSchedulable())
}
