package service

import (
	"context"
	"log/slog"
	"time"
)

type RateLimitMonitorState struct {
	GroupID       int64      `json:"group_id"`
	GroupName     string     `json:"group_name"`
	WindowMinutes int        `json:"window_minutes"`
	Threshold     int        `json:"threshold"`
	PauseMinutes  int        `json:"pause_minutes"`
	Count         int        `json:"count"`
	LastErrorAt   *time.Time `json:"last_error_at"`
	TriggeredAt   *time.Time `json:"triggered_at"`
	PausedUntil   *time.Time `json:"paused_until"`
	Permanent     bool       `json:"permanent"`
}
type RateLimitMonitorRepository interface {
	RecordGroup429(context.Context, int64) (*time.Time, bool, error)
	RateLimitMonitorStates(context.Context, []int64) (map[int64][]RateLimitMonitorState, error)
	ResetRateLimitMonitor(context.Context, int64) error
}
type RateLimitMonitorAdmin interface {
	RateLimitMonitorStates(context.Context, []int64) (map[int64][]RateLimitMonitorState, error)
	ResetRateLimitMonitor(context.Context, int64) error
}
type group429ObservedKey struct{}

// A single observed response may visit OpenAI's fastpath and generic handler.
// The marker is local to that call, not the request: retries still count.
func (s *RateLimitService) observeLegacyGroup429(ctx context.Context, a *Account, status int) context.Context {
	if s == nil || a == nil || status != 429 || ctx.Value(group429ObservedKey{}) != nil {
		return ctx
	}
	repo, ok := s.accountRepo.(RateLimitMonitorRepository)
	if !ok {
		return ctx
	}
	base, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	until, permanent, err := repo.RecordGroup429(base, a.ID)
	if err != nil {
		slog.Warn("group_429_record_failed", "account_id", a.ID, "error", err)
	} else {
		a.RateLimitMonitorUntil = until
		a.RateLimitMonitorPermanent = permanent
	}
	return context.WithValue(ctx, group429ObservedKey{}, true)
}
func (s *adminServiceImpl) RateLimitMonitorStates(ctx context.Context, ids []int64) (map[int64][]RateLimitMonitorState, error) {
	if repo, ok := s.accountRepo.(RateLimitMonitorRepository); ok {
		return repo.RateLimitMonitorStates(ctx, ids)
	}
	return nil, nil
}
func (s *adminServiceImpl) ResetRateLimitMonitor(ctx context.Context, id int64) error {
	if _, err := s.GetAccount(ctx, id); err != nil {
		return err
	}
	if repo, ok := s.accountRepo.(RateLimitMonitorRepository); ok {
		return repo.ResetRateLimitMonitor(ctx, id)
	}
	return nil
}
