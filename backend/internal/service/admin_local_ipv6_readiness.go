package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// The repository also enforces this cap across processes using checking leases.
	LocalIPv6ReadinessConcurrency    = 32
	localIPv6ReadinessRefill         = 250 * time.Millisecond
	localIPv6ReadinessIdle           = 2 * time.Second
	localIPv6ReadinessProbeTimeout   = 10 * time.Second
	localIPv6ReadinessRequestTimeout = 6 * time.Second
)

// Kept separate from ProxyRepository so legacy implementations remain compatible.
type ProxyReadinessRepository interface {
	ClaimLocalIPv6Readiness(context.Context, time.Time, int, time.Duration) ([]Proxy, error)
	CompleteLocalIPv6Readiness(context.Context, *Proxy, bool, string, time.Time) (bool, error)
}

func LocalIPv6ReadinessBackoff(attempt int) time.Duration {
	steps := [...]time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second, 300 * time.Second}
	if attempt < 1 {
		attempt = 1
	}
	if attempt > len(steps) {
		attempt = len(steps)
	}
	return steps[attempt-1]
}

// Never persist transport errors: url.Error can contain a credentialed proxy URL.
func SafeLocalIPv6ReadinessError(code string) string {
	switch code {
	case "timeout", "connect", "tls", "exit_mismatch", "http_status", "invalid_response", "invalid_proxy", "probe_failed":
		return code
	}
	return "probe_failed"
}

func localIPv6TransportError(err error) error {
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var record tls.RecordHeaderError
	var network net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &network) && network.Timeout()):
		return errors.New("timeout")
	case errors.As(err, &cert) || errors.As(err, &unknown) || errors.As(err, &host) || errors.As(err, &record):
		return errors.New("tls")
	default:
		return errors.New("connect")
	}
}

// Both the background worker and explicit administrator tests use this verifier.
// Normal TLS certificate verification is mandatory; redirects are not followed.
func probeLocalIPv6(ctx context.Context, p *Proxy) (*ProxyExitInfo, int64, error) {
	return probeLocalIPv6WithTimeout(ctx, p, 15*time.Second)
}

func probeLocalIPv6Readiness(ctx context.Context, p *Proxy) (*ProxyExitInfo, int64, error) {
	return probeLocalIPv6WithTimeout(ctx, p, localIPv6ReadinessRequestTimeout)
}

func probeLocalIPv6WithTimeout(ctx context.Context, p *Proxy, requestTimeout time.Duration) (*ProxyExitInfo, int64, error) {
	proxyURL, err := url.Parse(p.URL())
	if err != nil {
		return nil, 0, errors.New("invalid_proxy")
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 12 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: requestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return probeLocalIPv6WithClient(ctx, p, client, [2]string{"https://www.cloudflare.com/cdn-cgi/trace", "https://api6.ipify.org"})
}

func probeLocalIPv6WithClient(ctx context.Context, p *Proxy, client *http.Client, targets [2]string) (*ProxyExitInfo, int64, error) {
	expected, err := netip.ParseAddr(p.LocalIPv6Address)
	if err != nil || !expected.Is6() || expected.Is4In6() {
		return nil, 0, errors.New("invalid_proxy")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	start := time.Now()
	var primaryLatencyMS int64
	country := ""
	for i, target := range targets {
		u, e := url.Parse(target)
		if e != nil || u.Scheme != "https" {
			return nil, 0, errors.New("invalid_proxy")
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if e != nil {
			return nil, 0, errors.New("invalid_proxy")
		}
		resp, e := client.Do(req)
		if e != nil {
			return nil, 0, localIPv6TransportError(e)
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			return nil, 0, errors.New("http_status")
		}
		body, e := io.ReadAll(io.LimitReader(resp.Body, (16<<10)+1))
		_ = resp.Body.Close()
		if e != nil {
			return nil, 0, localIPv6TransportError(e)
		}
		if len(body) > 16<<10 {
			return nil, 0, errors.New("invalid_response")
		}
		actual := strings.TrimSpace(string(body))
		if i == 0 {
			actual = ""
			for _, line := range strings.Split(string(body), "\n") {
				if k, v, ok := strings.Cut(line, "="); ok {
					if k == "ip" {
						actual = strings.TrimSpace(v)
					}
					if k == "loc" {
						country = strings.TrimSpace(v)
					}
				}
			}
		}
		ip, e := netip.ParseAddr(actual)
		if e != nil || !ip.Is6() || ip.Is4In6() || ip != expected {
			return nil, 0, errors.New("exit_mismatch")
		}
		if i == 0 {
			// Preserve the existing single-Cloudflare latency metric. The second
			// target still must pass, but its verification time is not proxy latency.
			primaryLatencyMS = time.Since(start).Milliseconds()
		}
	}
	return &ProxyExitInfo{IP: expected.String(), CountryCode: country}, primaryLatencyMS, nil
}

func (s *adminServiceImpl) startLocalIPv6ReadinessWorker() {
	repo, ok := s.proxyRepo.(ProxyReadinessRepository)
	if !ok || s.localIPv6 == nil {
		return
	}
	go runLocalIPv6ReadinessWorker(context.Background(), repo, probeLocalIPv6Readiness)
}

type localIPv6ReadinessProbe func(context.Context, *Proxy) (*ProxyExitInfo, int64, error)

// Refill free slots together, not once per completion. This bounds claim traffic
// and lets fast probes make progress while other addresses are timing out.
func runLocalIPv6ReadinessWorker(ctx context.Context, repo ProxyReadinessRepository, probe localIPv6ReadinessProbe) {
	var active atomic.Int32
	var wg sync.WaitGroup
	defer wg.Wait()

	var delay time.Duration
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}

		delay = localIPv6ReadinessRefill
		free := LocalIPv6ReadinessConcurrency - int(active.Load())
		if free <= 0 {
			continue
		}
		claimCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		claimed, err := repo.ClaimLocalIPv6Readiness(claimCtx, time.Now(), free, time.Minute)
		cancel()
		if err != nil || len(claimed) == 0 {
			if err != nil {
				slog.Warn("local_ipv6_readiness_claim_failed")
			}
			delay = localIPv6ReadinessIdle
			continue
		}

		for _, p := range claimed {
			if p.Kind != ProxyKindLocalIPv6 || p.Status != StatusActive || p.ReadinessStatus != ProxyReadinessPending {
				continue
			}
			active.Add(1)
			wg.Go(func() {
				defer active.Add(-1)
				checkLocalIPv6Readiness(ctx, repo, &p, probe)
			})
		}
	}
}

func checkLocalIPv6Readiness(ctx context.Context, repo ProxyReadinessRepository, p *Proxy, probe localIPv6ReadinessProbe) {
	check, cancel := context.WithTimeout(ctx, localIPv6ReadinessProbeTimeout)
	_, _, probeErr := probe(check, p)
	cancel()
	failure := ""
	if probeErr != nil {
		failure = SafeLocalIPv6ReadinessError(probeErr.Error())
	}

	// A probe timeout must not prevent recording the next retry.
	finish, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if _, err := repo.CompleteLocalIPv6Readiness(finish, p, probeErr == nil, failure, time.Now()); err != nil {
		slog.Warn("local_ipv6_readiness_complete_failed")
	}
}
