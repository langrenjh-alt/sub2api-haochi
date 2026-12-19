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
	limit     int
	lease     time.Duration
}

func (r *readinessMemoryRepo) ClaimLocalIPv6Readiness(_ context.Context, _ time.Time, n int, lease time.Duration) ([]Proxy, error) {
	r.limit = n
	r.lease = lease
	return r.claimed, nil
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
	r := &readinessMemoryRepo{}
	next := time.Now().Add(time.Minute)
	for i := 0; i < 8; i++ {
		r.claimed = append(r.claimed, Proxy{ID: int64(i + 1), Kind: ProxyKindLocalIPv6, Status: StatusActive, ReadinessStatus: ProxyReadinessPending, ReadinessNextCheckAt: &next})
	}
	r.claimed = append(r.claimed, Proxy{ID: 99, Kind: ProxyKindLocalIPv6, Status: StatusActive})
	var active, maxActive atomic.Int32
	probe := func(_ context.Context, p *Proxy) (*ProxyExitInfo, int64, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maxActive.Load()
			if n <= old || maxActive.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		if p.ID%2 == 0 {
			return nil, 0, errors.New("timeout")
		}
		return nil, 0, errors.New("Get https://user:password@example.invalid: connection refused")
	}
	require.NoError(t, runLocalIPv6ReadinessBatch(context.Background(), r, time.Now(), probe))
	require.Equal(t, 4, r.limit)
	require.Equal(t, time.Minute, r.lease)
	require.LessOrEqual(t, maxActive.Load(), int32(4))
	require.Len(t, r.completed, 8)
	for _, p := range r.completed {
		require.NotEqualValues(t, 99, p.ID)
	}
	for _, e := range r.failures {
		require.Contains(t, []string{"timeout", "probe_failed"}, e)
		require.NotContains(t, e, "password")
	}
}

func TestLocalIPv6ReadinessBackoffAndSafeErrors(t *testing.T) {
	for i, want := range []time.Duration{15, 30, 60, 120, 300, 300, 300} {
		require.Equal(t, want*time.Second, LocalIPv6ReadinessBackoff(i+1))
	}
	require.Equal(t, 15*time.Second, LocalIPv6ReadinessBackoff(0))
	require.Equal(t, "probe_failed", SafeLocalIPv6ReadinessError(strings.Repeat("credential", 100)))
	require.EqualError(t, localIPv6TransportError(context.DeadlineExceeded), "timeout")
}
