package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLocalIPv6ReadinessProvisionAndEdit(t *testing.T) {
	s, r, _, _ := ipv6Fixture(t)
	ctx := context.Background()
	rows, err := s.CreateLocalIPv6Batch(ctx, 1, "pending")
	require.NoError(t, err)
	p := rows[0]
	require.Equal(t, ProxyReadinessPending, p.ReadinessStatus)
	require.Equal(t, StatusActive, p.Status)
	require.NotNil(t, p.ReadinessNextCheckAt)
	require.Zero(t, p.ReadinessAttempts)
	p.ReadinessStatus = ProxyReadinessReady
	at := time.Now()
	p.ReadinessReadyAt = &at
	r.rows[p.ID] = p
	ip := "2604:2dc0:14d:9aff::9999"
	r.bound = 1
	_, err = s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{LocalIPv6Address: &ip})
	require.ErrorIs(t, err, ErrProxyInUse)
	require.Equal(t, p.LocalIPv6Address, r.rows[p.ID].LocalIPv6Address)
	r.bound = 0
	changed, err := s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{LocalIPv6Address: &ip})
	require.NoError(t, err)
	require.Equal(t, ProxyReadinessPending, changed.ReadinessStatus)
	require.Nil(t, changed.ReadinessReadyAt)
	// Existing empty readiness remains inherited through ordinary administrative edits.
	p = *changed
	p.ReadinessStatus = ""
	p.ReadinessNextCheckAt = nil
	r.rows[p.ID] = p
	renamed, err := s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{Name: "legacy"})
	require.NoError(t, err)
	require.Empty(t, renamed.ReadinessStatus)
}

func TestLocalIPv6ReadinessDualTLSAndExactAddress(t *testing.T) {
	const ip = "2001:db8::1234"
	var second atomic.Int32
	var mode atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NotNil(t, r.TLS)
		if r.URL.Path == "/trace" {
			fmt.Fprintf(w, "ip=%s\nloc=ZZ\n", ip)
			return
		}
		second.Add(1)
		switch mode.Load() {
		case 1:
			fmt.Fprint(w, "2001:db8::9999")
		case 2:
			// Status alone is conclusive even if the error body is truncated.
			w.Header().Set("Content-Length", "25")
			w.WriteHeader(503)
		default:
			fmt.Fprint(w, ip)
		}
	}))
	defer server.Close()
	p := &Proxy{LocalIPv6Address: ip}
	targets := [2]string{server.URL + "/trace", server.URL + "/ip"}
	info, _, err := probeLocalIPv6WithClient(context.Background(), p, server.Client(), targets)
	require.NoError(t, err)
	require.Equal(t, ip, info.IP)
	require.EqualValues(t, 1, second.Load())
	mode.Store(1)
	_, _, err = probeLocalIPv6WithClient(context.Background(), p, server.Client(), targets)
	require.EqualError(t, err, "exit_mismatch")
	mode.Store(2)
	_, _, err = probeLocalIPv6WithClient(context.Background(), p, server.Client(), targets)
	require.EqualError(t, err, "http_status")
	// The normal client does not trust this fixture certificate. TLS cannot be bypassed.
	_, _, err = probeLocalIPv6WithClient(context.Background(), p, http.DefaultClient, targets)
	require.EqualError(t, err, "tls")
	_, _, err = probeLocalIPv6WithClient(context.Background(), p, server.Client(), [2]string{"http://example.invalid", targets[1]})
	require.EqualError(t, err, "invalid_proxy")
}

func TestLocalIPv6ReadinessLatencyExcludesSecondaryVerification(t *testing.T) {
	const ip = "2001:db8::1234"
	var secondary atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/trace" {
			fmt.Fprintf(w, "ip=%s\nloc=ZZ\n", ip)
			return
		}
		secondary.Add(1)
		time.Sleep(250 * time.Millisecond)
		fmt.Fprint(w, ip)
	}))
	defer server.Close()
	start := time.Now()
	info, latency, err := probeLocalIPv6WithClient(context.Background(), &Proxy{LocalIPv6Address: ip}, server.Client(), [2]string{server.URL + "/trace", server.URL + "/ip"})
	total := time.Since(start).Milliseconds()
	require.NoError(t, err)
	require.Equal(t, ip, info.IP)
	require.EqualValues(t, 1, secondary.Load(), "secondary verification must still execute")
	require.GreaterOrEqual(t, total-latency, int64(200), "secondary verification must not inflate the existing latency metric")
}

type readinessMemoryRepo struct {
	mu        sync.Mutex
	claimed   []Proxy
	completed []Proxy
	failures  []string
	ready     []bool
	limits    []int
	claimErr  error
	lease     time.Duration
}

func (r *readinessMemoryRepo) ClaimLocalIPv6Readiness(_ context.Context, _ time.Time, n int, lease time.Duration) ([]Proxy, error) {
	r.limits = append(r.limits, n)
	r.lease = lease
	n = min(n, len(r.claimed))
	rows := r.claimed[:n]
	r.claimed = r.claimed[n:]
	return rows, r.claimErr
}
func (r *readinessMemoryRepo) CompleteLocalIPv6Readiness(_ context.Context, p *Proxy, ready bool, failure string, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.completed = append(r.completed, *p)
	r.failures = append(r.failures, failure)
	r.ready = append(r.ready, ready)
	return true, nil
}

func TestLocalIPv6ReadinessWorkerBoundedAndLegacyExcluded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const capacity = LocalIPv6ReadinessConcurrency
		r := &readinessMemoryRepo{}
		next := time.Now().Add(time.Minute)
		for i := 1; i <= 2*capacity-1; i++ {
			r.claimed = append(r.claimed, Proxy{ID: int64(i), Kind: ProxyKindLocalIPv6, Status: StatusActive, ReadinessStatus: ProxyReadinessPending, ReadinessNextCheckAt: &next})
		}
		r.claimed = append(r.claimed,
			Proxy{ID: -1, Kind: ProxyKindLocalIPv6, Status: StatusActive},
			Proxy{ID: -2, Kind: ProxyKindLocalIPv6, Status: "inactive", ReadinessStatus: ProxyReadinessPending},
			Proxy{ID: -3, Kind: ProxyKindExternal, Status: StatusActive, ReadinessStatus: ProxyReadinessPending},
		)

		probe := func(ctx context.Context, p *Proxy) (*ProxyExitInfo, int64, error) {
			if p.ID == 1 {
				<-ctx.Done()
				return nil, 0, localIPv6TransportError(ctx.Err())
			}
			time.Sleep(localIPv6ReadinessRefill / 4)
			if p.ID%2 == 0 {
				return nil, 0, errors.New("Get https://user:password@example.invalid: connection refused")
			}
			return nil, 1, nil
		}

		// One stuck probe must not hold the rest of the queue until its deadline.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go runLocalIPv6ReadinessWorker(ctx, r, probe)
		time.Sleep(3 * localIPv6ReadinessRefill / 2)
		synctest.Wait()
		require.Equal(t, []int{capacity, capacity - 1}, r.limits)
		require.Equal(t, time.Minute, r.lease)
		require.Len(t, r.completed, 2*capacity-2)

		time.Sleep(localIPv6ReadinessProbeTimeout)
		cancel()
		synctest.Wait()
		require.Len(t, r.completed, 2*capacity-1)
		seen := map[int64]bool{}
		for i, p := range r.completed {
			require.Positive(t, p.ID)
			require.False(t, seen[p.ID])
			seen[p.ID] = true
			switch {
			case p.ID == 1:
				require.False(t, r.ready[i])
				require.Equal(t, "timeout", r.failures[i])
			case p.ID%2 == 0:
				require.False(t, r.ready[i])
				require.Equal(t, "probe_failed", r.failures[i])
			default:
				require.True(t, r.ready[i])
				require.Empty(t, r.failures[i])
			}
		}
	})
}

func TestLocalIPv6ReadinessIdleAndClaimFailureBackoff(t *testing.T) {
	for _, err := range []error{nil, errors.New("database unavailable")} {
		synctest.Test(t, func(t *testing.T) {
			r := &readinessMemoryRepo{claimErr: err}
			ctx, cancel := context.WithTimeout(context.Background(), localIPv6ReadinessIdle+time.Millisecond)
			defer cancel()
			runLocalIPv6ReadinessWorker(ctx, r, nil)
			require.Len(t, r.limits, 2)
			require.Empty(t, r.completed)
		})
	}
}

func TestLocalIPv6ReadinessBackoffAndSafeErrors(t *testing.T) {
	for i, want := range []time.Duration{5, 15, 30, 60, 120, 300, 300} {
		require.Equal(t, want*time.Second, LocalIPv6ReadinessBackoff(i+1))
	}
	require.Equal(t, 5*time.Second, LocalIPv6ReadinessBackoff(0))
	require.Equal(t, "probe_failed", SafeLocalIPv6ReadinessError(strings.Repeat("credential", 100)))
	require.EqualError(t, localIPv6TransportError(context.DeadlineExceeded), "timeout")
}
