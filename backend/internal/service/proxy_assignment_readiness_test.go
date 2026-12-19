package service

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type readinessAssignmentProxyRepo struct {
	ProxyRepository
	p     *Proxy
	err   error
	calls int
}

func (r *readinessAssignmentProxyRepo) GetByID(context.Context, int64) (*Proxy, error) {
	r.calls++
	return r.p, r.err
}
func TestProxyReadinessAssignmentCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, kind, state string
		want              bool
	}{
		{"external unchanged", ProxyKindExternal, "pending", true}, {"legacy local", ProxyKindLocalIPv6, "", true},
		{"ready local", ProxyKindLocalIPv6, ProxyReadinessReady, true}, {"pending local", ProxyKindLocalIPv6, ProxyReadinessPending, false},
		{"unknown local state fails closed", ProxyKindLocalIPv6, "unexpected", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Proxy{Kind: tc.kind, ReadinessStatus: tc.state}
			require.Equal(t, tc.want, ProxyReadyForAssignment(p))
			id := int64(11)
			r := &readinessAssignmentProxyRepo{p: p}
			err := validateProxyAssignmentReadiness(context.Background(), r, &id)
			if tc.want {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrProxyNotReady)
			}
		})
	}
	require.False(t, ProxyReadyForAssignment(nil))
	zero := int64(0)
	require.NoError(t, validateProxyAssignmentReadiness(context.Background(), nil, nil))
	require.NoError(t, validateProxyAssignmentReadiness(context.Background(), nil, &zero))
	id := int64(11)
	require.Error(t, validateProxyAssignmentReadiness(context.Background(), nil, &id))
	repo := &readinessAssignmentProxyRepo{}
	require.ErrorIs(t, validateProxyAssignmentReadiness(context.Background(), repo, &id), ErrProxyNotFound)
	repo.err = errors.New("db failure")
	require.ErrorIs(t, validateProxyAssignmentReadiness(context.Background(), repo, &id), repo.err)
}
func TestAdminCreateAccountRejectsPendingProxyBeforeSideEffects(t *testing.T) {
	id := int64(9)
	repo := &readinessAssignmentProxyRepo{p: &Proxy{ID: id, Kind: ProxyKindLocalIPv6, ReadinessStatus: ProxyReadinessPending}}
	s := &adminServiceImpl{proxyRepo: repo}
	_, err := s.CreateAccount(context.Background(), &CreateAccountInput{ProxyID: &id})
	require.ErrorIs(t, err, ErrProxyNotReady)
	require.Equal(t, 1, repo.calls)
}
func TestProxyFallbackDoesNotSelectPendingLocal(t *testing.T) {
	id := int64(2)
	start := Proxy{ID: 1, FallbackMode: FallbackModeProxy, BackupProxyID: &id}
	for _, state := range []string{ProxyReadinessPending, "unknown"} {
		next, change := ResolveProxyFallbackTarget(start, map[int64]Proxy{2: {ID: 2, Kind: ProxyKindLocalIPv6, Status: StatusActive, ReadinessStatus: state}}, time.Now())
		require.False(t, change)
		require.Nil(t, next)
	}
	for _, state := range []string{"", ProxyReadinessReady} {
		next, change := ResolveProxyFallbackTarget(start, map[int64]Proxy{2: {ID: 2, Kind: ProxyKindLocalIPv6, Status: StatusActive, ReadinessStatus: state}}, time.Now())
		require.True(t, change)
		require.Equal(t, id, *next)
	}
}

func TestAdminUpdateAccountRejectsPendingProxyBeforeWrite(t *testing.T) {
	id := int64(9)
	base := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{1: {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive}}}
	repo := &readinessAssignmentProxyRepo{p: &Proxy{ID: id, Kind: ProxyKindLocalIPv6, ReadinessStatus: ProxyReadinessPending}}
	s := &adminServiceImpl{accountRepo: &upstreamBillingProbeAdminRepo{base}, proxyRepo: repo}
	_, err := s.UpdateAccount(context.Background(), 1, &UpdateAccountInput{ProxyID: &id})
	require.ErrorIs(t, err, ErrProxyNotReady)
	require.Nil(t, base.accounts[1].ProxyID)
}
func TestAdminBulkUpdateAccountsRejectsPendingProxyBeforeWrite(t *testing.T) {
	id := int64(9)
	base := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{1: {ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive}}}
	repo := &readinessAssignmentProxyRepo{p: &Proxy{ID: id, Kind: ProxyKindLocalIPv6, ReadinessStatus: ProxyReadinessPending}}
	s := &adminServiceImpl{accountRepo: &upstreamBillingProbeAdminRepo{base}, proxyRepo: repo}
	_, err := s.BulkUpdateAccounts(context.Background(), &BulkUpdateAccountsInput{AccountIDs: []int64{1}, ProxyID: &id})
	require.ErrorIs(t, err, ErrProxyNotReady)
	require.Empty(t, base.bulkUpdates)
}
