package localipv6

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeAddresses struct {
	bound   map[string]bool
	failAdd bool
	deleted []string
}

func (f *fakeAddresses) List(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for k, v := range f.bound {
		out[k] = v
	}
	return out, nil
}
func (f *fakeAddresses) Add(_ context.Context, a string) error {
	if f.failAdd {
		return fmt.Errorf("injected address failure")
	}
	f.bound[a] = true
	return nil
}
func (f *fakeAddresses) Delete(_ context.Context, a string) error {
	delete(f.bound, a)
	f.deleted = append(f.deleted, a)
	return nil
}
func newTestAgent(t *testing.T) (*Agent, *fakeAddresses) {
	t.Helper()
	cfg := Config{Prefix: netip.MustParsePrefix("2604:2dc0:14d:9a00::/56"), Excluded: []netip.Prefix{netip.MustParsePrefix("2604:2dc0:14d:9a00::/64"), netip.MustParsePrefix("2604:2dc0:14d:9a01::/64")}, Interface: "test", Listen: "127.0.0.1:33128", StateFile: filepath.Join(t.TempDir(), "state.json")}
	addresses := &fakeAddresses{bound: map[string]bool{"2604:2dc0:14d:9a00::123": true}}
	a, err := NewAgent(cfg, addresses)
	require.NoError(t, err)
	return a, addresses
}
func testUpsert(n int) Upsert {
	return Upsert{Entry: Entry{ID: fmt.Sprintf("%032x", n), Enabled: true}, Password: strings.Repeat("p", 64)}
}

func TestLocalIPv6Generate10000UniqueDistributedAndRestart(t *testing.T) {
	a, addresses := newTestAgent(t)
	ctx := context.Background()
	unique := map[string]bool{}
	strata := map[string]int{}
	for batch := 0; batch < 50; batch++ {
		m := Mutation{}
		for i := 0; i < 200; i++ {
			m.Upsert = append(m.Upsert, testUpsert(batch*200+i+1))
		}
		entries, err := a.Mutate(ctx, m)
		require.NoError(t, err)
		for _, e := range entries {
			require.False(t, unique[e.Address])
			unique[e.Address] = true
			p := netip.PrefixFrom(netip.MustParseAddr(e.Address), 64).Masked().String()
			strata[p]++
		}
	}
	require.Len(t, unique, 10000)
	require.Len(t, strata, 254)
	for _, count := range strata {
		require.True(t, count == 39 || count == 40)
	}
	restarted, err := NewAgent(a.cfg, addresses)
	require.NoError(t, err)
	require.NoError(t, restarted.Reconcile(ctx))
	status, err := restarted.Status(ctx)
	require.NoError(t, err)
	require.Equal(t, 10000, status.Entries)
	require.Equal(t, 10000, status.Bound)
	data, err := os.ReadFile(a.cfg.StateFile)
	require.NoError(t, err)
	require.NotContains(t, string(data), strings.Repeat("p", 64))
	require.True(t, addresses.bound["2604:2dc0:14d:9a00::123"])
	t.Log("unique=10000; distributed /64s=254; restart stable; existing address preserved; passwords hashed")
}
func TestLocalIPv6LifecycleAndBusyGuard(t *testing.T) {
	a, addresses := newTestAgent(t)
	ctx := context.Background()
	input := testUpsert(1)
	entries, err := a.Mutate(ctx, Mutation{Upsert: []Upsert{input}})
	require.NoError(t, err)
	first := entries[0].Address
	req := httptest.NewRequest("CONNECT", "https://example.com:443", nil)
	req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(input.ID+":"+input.Password)))
	_, release, ok := a.authorize(req)
	require.True(t, ok)
	input.Address = "2604:2dc0:14d:9aee::1234"
	_, err = a.Mutate(ctx, Mutation{Upsert: []Upsert{input}})
	require.ErrorContains(t, err, "active connections")
	_, err = a.Mutate(ctx, Mutation{Delete: []string{input.ID}})
	require.ErrorContains(t, err, "active connections")
	release()
	_, err = a.Mutate(ctx, Mutation{Upsert: []Upsert{input}})
	require.NoError(t, err)
	require.False(t, addresses.bound[first])
	require.True(t, addresses.bound[input.Address])
	input.Enabled = false
	_, err = a.Mutate(ctx, Mutation{Upsert: []Upsert{input}})
	require.NoError(t, err)
	_, _, ok = a.authorize(req)
	require.False(t, ok)
	_, err = a.Mutate(ctx, Mutation{Delete: []string{input.ID}})
	require.NoError(t, err)
	require.False(t, addresses.bound[input.Address])
	require.True(t, addresses.bound["2604:2dc0:14d:9a00::123"])
}
func TestLocalIPv6RejectForeignReservedDuplicateAndRollback(t *testing.T) {
	a, addresses := newTestAgent(t)
	ctx := context.Background()
	for _, ip := range []string{"::1", "127.0.0.1", "::ffff:192.0.2.1", "fd00::123", "2604:2dc0:14d:9b00::123", "2604:2dc0:14d:9a01::123", "2604:2dc0:14d:9a02::", "2604:2dc0:14d:9a02::123%eth0"} {
		u := testUpsert(1)
		u.Address = ip
		_, err := a.Mutate(ctx, Mutation{Upsert: []Upsert{u}})
		require.Error(t, err, ip)
	}
	u := testUpsert(1)
	u.Address = "2604:2dc0:14d:9a02::123"
	addresses.bound[u.Address] = true
	_, err := a.Mutate(ctx, Mutation{Upsert: []Upsert{u}})
	require.ErrorContains(t, err, "already allocated")
	delete(addresses.bound, u.Address)
	addresses.failAdd = true
	_, err = a.Mutate(ctx, Mutation{Upsert: []Upsert{u}})
	require.Error(t, err)
	require.Empty(t, a.state.Entries)
	require.Empty(t, a.state.Owned)
	require.True(t, addresses.bound["2604:2dc0:14d:9a00::123"])
}
func TestLocalIPv6CrashJournalReconcilesOnlyOwnedAddresses(t *testing.T) {
	a, addresses := newTestAgent(t)
	desired := "2604:2dc0:14d:9a02::123"
	orphan := "2604:2dc0:14d:9a02::456"
	u := testUpsert(1)
	a.state.Entries[u.ID] = storedEntry{Entry: Entry{ID: u.ID, Address: desired, Enabled: true}, PasswordHash: strings.Repeat("a", 64)}
	a.state.Owned[desired] = true
	a.state.Owned[orphan] = true
	addresses.bound[orphan] = true
	require.NoError(t, a.persist(a.state))
	b, err := NewAgent(a.cfg, addresses)
	require.NoError(t, err)
	require.NoError(t, b.Reconcile(context.Background()))
	require.True(t, addresses.bound[desired])
	require.False(t, addresses.bound[orphan])
	require.True(t, addresses.bound["2604:2dc0:14d:9a00::123"])
}
func TestLocalIPv6AuthenticationAndDestinationBoundary(t *testing.T) {
	a, _ := newTestAgent(t)
	r := httptest.NewRequest("CONNECT", "https://example.com:443", nil)
	w := httptest.NewRecorder()
	a.ProxyHandler().ServeHTTP(w, r)
	require.Equal(t, 407, w.Code)
	for _, ip := range []string{"::1", "::ffff:127.0.0.1", "fc00::1", "fe80::1", "ff02::1", "2001:db8::1", "64:ff9b::7f00:1", "2604:2dc0:14d:9a02::1"} {
		require.False(t, publicDestination(netip.MustParseAddr(ip), a.cfg.Prefix), ip)
	}
	require.True(t, publicDestination(netip.MustParseAddr("2606:4700::6810:7b60"), a.cfg.Prefix))
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/v1/entries", strings.NewReader(`{"upsert":[],"unknown":true}`))
	a.ControlHandler().ServeHTTP(w, r)
	require.Equal(t, 400, w.Code)
}
