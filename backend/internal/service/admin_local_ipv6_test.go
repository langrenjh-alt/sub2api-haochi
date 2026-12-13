package service

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/localipv6"
	"github.com/stretchr/testify/require"
)

type ipv6MemoryAddresses map[string]bool

func (m ipv6MemoryAddresses) List(context.Context) (map[string]bool, error) {
	r := map[string]bool{}
	for k, v := range m {
		r[k] = v
	}
	return r, nil
}
func (m ipv6MemoryAddresses) Add(_ context.Context, a string) error    { m[a] = true; return nil }
func (m ipv6MemoryAddresses) Delete(_ context.Context, a string) error { delete(m, a); return nil }

type ipv6MemoryRepo struct {
	ProxyRepository
	rows                               map[int64]Proxy
	next                               int64
	failCreate, failUpdate, failDelete bool
	bound                              int64
}

func (r *ipv6MemoryRepo) Create(_ context.Context, p *Proxy) error {
	if r.failCreate {
		return errors.New("db create failed")
	}
	r.next++
	p.ID = r.next
	r.rows[p.ID] = *p
	return nil
}
func (r *ipv6MemoryRepo) GetByID(_ context.Context, id int64) (*Proxy, error) {
	p, ok := r.rows[id]
	if !ok {
		return nil, ErrProxyNotFound
	}
	return &p, nil
}
func (r *ipv6MemoryRepo) Update(_ context.Context, p *Proxy) error {
	if r.failUpdate {
		return errors.New("db update failed")
	}
	r.rows[p.ID] = *p
	return nil
}
func (r *ipv6MemoryRepo) Delete(_ context.Context, id int64) error {
	if r.failDelete {
		return errors.New("db delete failed")
	}
	delete(r.rows, id)
	return nil
}
func (r *ipv6MemoryRepo) CountAccountsByProxyID(context.Context, int64) (int64, error) {
	return r.bound, nil
}
func (r *ipv6MemoryRepo) ListAllForFallback(context.Context) ([]Proxy, error) {
	out := []Proxy{}
	for _, p := range r.rows {
		out = append(out, p)
	}
	return out, nil
}
func ipv6Fixture(t *testing.T) (*adminServiceImpl, *ipv6MemoryRepo, *localipv6.Agent, ipv6MemoryAddresses) {
	t.Helper()
	m := ipv6MemoryAddresses{"2604:2dc0:14d:9a00::1": true}
	a, err := localipv6.NewAgent(localipv6.Config{Prefix: netip.MustParsePrefix("2604:2dc0:14d:9a00::/56"), Excluded: []netip.Prefix{netip.MustParsePrefix("2604:2dc0:14d:9a00::/64")}, Listen: "127.0.0.1:33128", StateFile: filepath.Join(t.TempDir(), "state.json")}, m)
	require.NoError(t, err)
	r := &ipv6MemoryRepo{rows: map[int64]Proxy{}}
	return &adminServiceImpl{proxyRepo: r, localIPv6: a}, r, a, m
}
func TestLocalIPv6ProxyLifecycle(t *testing.T) {
	s, r, a, m := ipv6Fixture(t)
	ctx := context.Background()
	rows, err := s.CreateLocalIPv6Batch(ctx, 3, "test")
	require.NoError(t, err)
	require.Len(t, rows, 3)
	for _, p := range rows {
		require.Equal(t, ProxyKindLocalIPv6, p.Kind)
		require.Equal(t, p.LocalIPv6ID, p.Username)
		require.Len(t, p.Password, 64)
		require.True(t, m[p.LocalIPv6Address])
	}
	old := rows[0]
	address := "2604:2dc0:14d:9aff::1234"
	p, err := s.UpdateProxy(ctx, old.ID, &UpdateProxyInput{Name: "renamed", LocalIPv6Address: &address})
	require.NoError(t, err)
	require.Equal(t, old.Password, p.Password)
	require.False(t, m[old.LocalIPv6Address])
	require.True(t, m[address])
	_, err = s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{Status: "inactive"})
	require.NoError(t, err)
	snap, _ := a.Snapshot(ctx)
	for _, e := range snap {
		if e.ID == p.LocalIPv6ID {
			require.False(t, e.Enabled)
		}
	}
	r.bound = 1
	require.ErrorIs(t, s.DeleteProxy(ctx, p.ID), ErrProxyInUse)
	require.True(t, m[address])
	r.bound = 0
	require.NoError(t, s.DeleteProxy(ctx, p.ID))
	require.False(t, m[address])
	require.True(t, m["2604:2dc0:14d:9a00::1"])
	require.Len(t, r.rows, 2)
}
func TestLocalIPv6ProxyDatabaseFailureCompensation(t *testing.T) {
	s, r, a, m := ipv6Fixture(t)
	ctx := context.Background()
	r.failCreate = true
	_, err := s.CreateLocalIPv6Batch(ctx, 2, "")
	require.Error(t, err)
	entries, _ := a.Snapshot(ctx)
	require.Empty(t, entries)
	require.Len(t, m, 1)
	r.failCreate = false
	rows, err := s.CreateLocalIPv6Batch(ctx, 1, "")
	require.NoError(t, err)
	old := rows[0]
	newIP := "2604:2dc0:14d:9aff::5555"
	r.failUpdate = true
	_, err = s.UpdateProxy(ctx, old.ID, &UpdateProxyInput{LocalIPv6Address: &newIP})
	require.Error(t, err)
	require.True(t, m[old.LocalIPv6Address])
	require.False(t, m[newIP])
	require.Equal(t, old.LocalIPv6Address, r.rows[old.ID].LocalIPv6Address)
	r.failUpdate = false
	r.failDelete = true
	require.Error(t, s.DeleteProxy(ctx, old.ID))
	require.True(t, m[old.LocalIPv6Address])
	entries, _ = a.Snapshot(ctx)
	require.Len(t, entries, 1)
}
func TestLocalIPv6ProxyReconciliationAndValidation(t *testing.T) {
	s, r, a, m := ipv6Fixture(t)
	ctx := context.Background()
	for _, n := range []int{0, 201} {
		_, err := s.CreateLocalIPv6Batch(ctx, n, "")
		require.Error(t, err)
	}
	_, err := s.CreateProxy(ctx, &CreateProxyInput{Kind: ProxyKindLocalIPv6, LocalIPv6Address: "2604:2dc0:14d:9a00::22"})
	require.Error(t, err)
	rows, err := s.CreateLocalIPv6Batch(ctx, 2, "")
	require.NoError(t, err)
	p := rows[0]
	_, err = s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{Host: "elsewhere"})
	require.Error(t, err)
	_, err = s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{FallbackMode: FallbackModeDirect})
	require.Error(t, err)
	_, err = s.UpdateProxy(ctx, p.ID, &UpdateProxyInput{Status: "invalid"})
	require.Error(t, err)
	_, err = a.Mutate(ctx, localipv6.Mutation{Delete: []string{p.LocalIPv6ID}})
	require.NoError(t, err)
	delete(r.rows, rows[1].ID)
	require.NoError(t, s.reconcileLocalIPv6(ctx))
	entries, _ := a.Snapshot(ctx)
	require.Len(t, entries, 1)
	require.Equal(t, p.LocalIPv6Address, entries[0].Address)
	require.True(t, m[p.LocalIPv6Address])
	require.False(t, m[rows[1].LocalIPv6Address])
}
func TestLocalIPv6ProxyDisabledAgent(t *testing.T) {
	s := &adminServiceImpl{}
	status, err := s.LocalIPv6Status(context.Background())
	require.NoError(t, err)
	require.False(t, status.Enabled)
	_, err = s.CreateLocalIPv6Batch(context.Background(), 1, "")
	require.Error(t, err)
}
