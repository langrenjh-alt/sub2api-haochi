package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestManualSchedulingFingerprintAutomaticAndManual(t *testing.T) {
	on, off := true, false
	a := &Account{Status: StatusActive, Schedulable: false, ManualSchedulable: &on, FingerprintHoldCount: 1}
	require.False(t, a.IsSchedulable())
	require.True(t, a.CanFingerprintMonitor())
	a.FingerprintHoldCount = 0
	require.False(t, a.CanFingerprintMonitor(), "unrelated off switch")
	future := time.Now().Add(time.Minute)
	a.RateLimitMonitorUntil = &future
	require.True(t, a.CanFingerprintMonitor(), "timed 429 pause")
	expired := time.Now().Add(-time.Minute)
	a.RateLimitMonitorUntil = &expired
	require.False(t, a.CanFingerprintMonitor(), "expired 429 is not an active hold")
	a.RateLimitMonitorPermanent = true
	require.True(t, a.CanFingerprintMonitor())
	a.ManualSchedulable = &off
	require.False(t, a.CanFingerprintMonitor())
	a.ManualSchedulable = &on
	a.Status = StatusError
	require.False(t, a.CanFingerprintMonitor())
	a.Status = StatusActive
	past := time.Now().Add(-time.Minute)
	a.AutoPauseOnExpired = true
	a.ExpiresAt = &past
	require.False(t, a.CanFingerprintMonitor())
	a.AutoPauseOnExpired = false
	a.MarkManualScheduling(false)
	value, explicit := a.ManualSchedulingIntent()
	require.True(t, explicit)
	require.False(t, value)
	a.ClearManualSchedulingIntent()
	_, explicit = a.ManualSchedulingIntent()
	require.False(t, explicit)
}

type manualLeaseStore struct {
	FingerprintStore
	mu      sync.Mutex
	claimed bool
	entered chan struct{}
	release chan struct{}
}

func (s *manualLeaseStore) Reconcile(context.Context) error { return nil }
func (s *manualLeaseStore) Claim(context.Context, int) ([]FingerprintJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claimed {
		return nil, nil
	}
	s.claimed = true
	return []FingerprintJob{{AccountID: 1, GroupID: 2, Model: "m", Lease: "lease"}}, nil
}
func (s *manualLeaseStore) Owns(context.Context, FingerprintJob) (bool, error) { return false, nil }
func (s *manualLeaseStore) Abandon(ctx context.Context, j FingerprintJob) error {
	close(s.entered)
	<-s.release
	return nil
}
func TestFingerprintAbandonCompletesBeforeRunnerStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &manualLeaseStore{entered: make(chan struct{}), release: make(chan struct{})}
	r := &FingerprintRunner{store: s, cancel: cancel, done: make(chan struct{})}
	go r.loop(ctx)
	select {
	case <-s.entered:
	case <-time.After(time.Second):
		t.Fatal("lease was not abandoned")
	}
	stopped := make(chan struct{})
	go func() { r.Stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("runner stopped before lease cleanup")
	case <-time.After(20 * time.Millisecond):
	}
	close(s.release)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("runner did not stop")
	}
}
