package repository

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestOpenAILargeBodyHeaderTimeoutAndPoolReuse(t *testing.T) {
	for _, tc := range []struct {
		name string
		h2   bool
		tls  bool
	}{
		{name: "HTTP1"},
		{name: "HTTP2", h2: true},
		{name: "TLSFingerprint", tls: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.OpenAIResponseHeaderTimeout = 30
			cfg.Gateway.OpenAIHTTP2.Enabled = tc.h2
			s := NewHTTPUpstream(cfg).(*httpUpstreamService)
			fp := &tlsfingerprint.Profile{Name: "test"}
			const proxy = "http://127.0.0.1:8080"
			get := func(size int64, want time.Duration) *upstreamClientEntry {
				t.Helper()
				var entry *upstreamClientEntry
				var err error
				if tc.tls {
					entry, err = s.getClientEntryWithTLSForSize(proxy, 1, 5, fp, service.HTTPUpstreamProfileOpenAI, size, false, true)
				} else {
					entry, err = s.getClientEntryForSize(proxy, 1, 5, service.HTTPUpstreamProfileOpenAI, size, false, true)
				}
				require.NoError(t, err)
				tr := entry.client.Transport.(*http.Transport)
				require.Equal(t, want, tr.ResponseHeaderTimeout)
				require.Equal(t, tc.h2, tr.ForceAttemptHTTP2)
				return entry
			}

			small := get(20_000_000, 30*time.Second)
			large := get(20_000_001, 90*time.Second)
			require.NotSame(t, small, large)
			require.Same(t, small, get(19_999_999, 30*time.Second))
			require.Same(t, large, get(60_295_914, 90*time.Second))
			require.Same(t, small, get(-1, 30*time.Second))
			require.Len(t, s.clients, 2)
		})
	}
}

func TestOpenAILargeBodyPreservesOtherTimeouts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile service.HTTPUpstreamProfile
		openAI  int
		want    time.Duration
	}{
		{"unlimited", service.HTTPUpstreamProfileOpenAI, 0, 0},
		{"longer", service.HTTPUpstreamProfileOpenAI, 120, 120 * time.Second},
		{"generic", service.HTTPUpstreamProfileDefault, 30, 45 * time.Second},
		{"longStream", service.HTTPUpstreamProfileLongStream, 30, 45 * time.Second},
		{"grok", service.HTTPUpstreamProfileGrok, 30, 60 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.OpenAIResponseHeaderTimeout = tc.openAI
			cfg.Gateway.ResponseHeaderTimeout = 45
			cfg.Gateway.GrokResponseHeaderTimeout = 60
			s := NewHTTPUpstream(cfg).(*httpUpstreamService)
			entry, err := s.getClientEntryForSize("", 1, 5, tc.profile, 60_295_914, false, true)
			require.NoError(t, err)
			require.Equal(t, tc.want, entry.client.Transport.(*http.Transport).ResponseHeaderTimeout)
		})
	}
}
