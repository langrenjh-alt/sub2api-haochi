package repository

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// Keep the sole HTTP/1 business connection checked out. A monitor using
// that client would time out before the server saw it.
func TestFingerprintTransportIndependentOfFullBusinessPool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/business" {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write([]byte("x"))
	}))
	defer srv.Close()
	cfg := &config.Config{}
	cfg.Gateway.ConnectionPoolIsolation = config.ConnectionPoolIsolationAccount
	business := NewHTTPUpstream(cfg)
	monitor := NewFingerprintTransport(cfg)
	c, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, _ := http.NewRequestWithContext(c, "GET", srv.URL+"/business", nil)
	live, err := business.Do(req, "", 37, 1)
	require.NoError(t, err)
	defer live.Body.Close()
	// Control: a second business request really is blocked by MaxConnsPerHost=1.
	short, end := context.WithTimeout(t.Context(), 120*time.Millisecond)
	req, _ = http.NewRequestWithContext(short, "GET", srv.URL+"/next", nil)
	_, err = business.Do(req, "", 37, 1)
	end()
	require.Error(t, err)
	probe, done := context.WithTimeout(t.Context(), 2*time.Second)
	defer done()
	req, _ = http.NewRequestWithContext(probe, "GET", srv.URL+"/monitor", nil)
	res, err := monitor.DoWithTLS(req, "", 37, 1, nil)
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	res.Body.Close()
}
