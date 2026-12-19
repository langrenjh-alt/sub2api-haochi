package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type crsReadinessProxyRepo struct {
	ProxyRepository
	proxies []Proxy
	listErr error
	listed  int
	created int
}

func (r *crsReadinessProxyRepo) ListAllForFallback(context.Context) ([]Proxy, error) {
	r.listed++
	return r.proxies, r.listErr
}

func (r *crsReadinessProxyRepo) Create(_ context.Context, p *Proxy) error {
	r.created++
	p.ID = 900
	return nil
}

func TestCRSProxyDedupCacheIncludesPendingAndFailsClosed(t *testing.T) {
	r := &crsReadinessProxyRepo{proxies: []Proxy{{ID: 1, Kind: ProxyKindLocalIPv6, ReadinessStatus: ProxyReadinessPending}}}
	s := &CRSSyncService{proxyRepo: r}
	p, err := s.loadProxyDedupCache(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, r.proxies, p)
	require.Equal(t, 1, r.listed)
	r.listErr = errors.New("read failure")
	p, err = s.loadProxyDedupCache(context.Background(), true)
	require.ErrorIs(t, err, r.listErr)
	require.Nil(t, p)
	p, err = s.loadProxyDedupCache(context.Background(), false)
	require.NoError(t, err)
	require.Nil(t, p)
	require.Equal(t, 2, r.listed)
}

func TestCRSProxyDedupNeverClonesPendingLocalAsExternal(t *testing.T) {
	for _, tc := range []struct {
		name, kind, readiness, status string
		wantCreate                    bool
		wantPending, wantError        bool
	}{
		{name: "pending active", kind: ProxyKindLocalIPv6, readiness: ProxyReadinessPending, status: StatusActive, wantPending: true},
		{name: "pending inactive", kind: ProxyKindLocalIPv6, readiness: ProxyReadinessPending, status: "inactive", wantPending: true},
		{name: "unknown local", kind: ProxyKindLocalIPv6, readiness: "unknown", status: StatusActive, wantPending: true},
		{name: "legacy local", kind: ProxyKindLocalIPv6, status: StatusActive},
		{name: "ready local", kind: ProxyKindLocalIPv6, readiness: ProxyReadinessReady, status: StatusActive},
		{name: "disabled local", kind: ProxyKindLocalIPv6, readiness: ProxyReadinessReady, status: "inactive", wantError: true},
		{name: "active external", kind: ProxyKindExternal, status: StatusActive},
		{name: "inactive external legacy behavior", kind: ProxyKindExternal, status: "inactive", wantCreate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &crsReadinessProxyRepo{}
			s := &CRSSyncService{proxyRepo: r}
			cache := []Proxy{{ID: 7, Kind: tc.kind, ReadinessStatus: tc.readiness, Status: tc.status,
				Protocol: "socks5", Host: "127.0.0.1", Port: 33130, Username: "fixture-user", Password: "fixture-password"}}
			src := &crsProxy{Protocol: "socks5h", Host: "127.0.0.1", Port: 33130, Username: "fixture-user", Password: "fixture-password"}
			id, err := s.mapOrCreateProxy(context.Background(), true, &cache, src, "fixture")
			if tc.wantPending {
				require.ErrorIs(t, err, ErrProxyNotReady)
				require.Nil(t, id)
			} else if tc.wantError {
				require.Error(t, err)
				require.Nil(t, id)
			} else {
				require.NoError(t, err)
				require.NotNil(t, id)
				if tc.wantCreate {
					require.EqualValues(t, 900, *id)
				} else {
					require.EqualValues(t, 7, *id)
				}
			}
			if tc.wantCreate {
				require.Equal(t, 1, r.created)
			} else {
				require.Zero(t, r.created)
			}
		})
	}
}

func TestCRSProxyDedupExistingExternalDoesNotMaskPendingLocal(t *testing.T) {
	r := &crsReadinessProxyRepo{}
	s := &CRSSyncService{proxyRepo: r}
	cache := []Proxy{
		{ID: 1, Kind: ProxyKindExternal, Status: StatusActive, Protocol: "http", Host: "127.0.0.1", Port: 33130},
		{ID: 2, Kind: ProxyKindLocalIPv6, Status: StatusActive, ReadinessStatus: ProxyReadinessPending, Protocol: "http", Host: "127.0.0.1", Port: 33130},
	}
	id, err := s.mapOrCreateProxy(context.Background(), true, &cache, &crsProxy{Protocol: "http", Host: "127.0.0.1", Port: 33130}, "fixture")
	require.ErrorIs(t, err, ErrProxyNotReady)
	require.Nil(t, id)
	require.Zero(t, r.created)
}
