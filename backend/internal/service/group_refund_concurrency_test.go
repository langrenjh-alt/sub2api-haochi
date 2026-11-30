//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

type refundSlotCache struct {
	schedulerTestConcurrencyCache
	mu     sync.Mutex
	used   map[int64]int
	limits []int
	ids    []int64
	err    error
}

func (c *refundSlotCache) AcquireAccountSlot(_ context.Context, id int64, limit int, _ string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ids = append(c.ids, id)
	c.limits = append(c.limits, limit)
	if c.err != nil {
		return false, c.err
	}
	if c.used[id] >= limit {
		return false, nil
	}
	c.used[id]++
	return true, nil
}
func (c *refundSlotCache) ReleaseAccountSlot(_ context.Context, id int64, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used[id]--
	return nil
}

func refundTestGroup(platform string) *Group {
	return &Group{ID: 10, Platform: platform, Status: StatusActive, Hydrated: true,
		RefundConcurrencyEnabled: true, RefundConcurrencyNewRequestPercent: 90}
}
func refundTestAccounts(platform string) []Account {
	// Deliberately reverse ID order and make the larger ID higher priority.
	return []Account{
		{ID: 20, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 100, Priority: 0, GroupIDs: []int64{10}},
		{ID: 10, Platform: platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 100, Priority: 100, GroupIDs: []int64{10}},
	}
}

func TestRefundConcurrencyLimits(t *testing.T) {
	g := refundTestGroup(PlatformOpenAI)
	for _, tc := range []struct{ total, percent, want int }{
		{100, 90, 90}, {100, 75, 75}, {11, 90, 9}, {1, 90, 1}, {0, 90, 0}, {-1, 90, -1}, {100, 100, 100}, {100, 0, 90},
	} {
		t.Run(fmt.Sprintf("%d/%d", tc.total, tc.percent), func(t *testing.T) {
			g.RefundConcurrencyNewRequestPercent = tc.percent
			require.Equal(t, tc.want, g.RefundNewRequestConcurrency(tc.total))
		})
	}
	g.RefundConcurrencyEnabled = false
	require.Equal(t, 100, g.RefundNewRequestConcurrency(100))
	require.Equal(t, 100, (*Group)(nil).RefundNewRequestConcurrency(100))
	for _, value := range []int{-1, 0, 101} {
		require.Error(t, ValidateRefundConcurrencyPercent(value))
	}
	for _, value := range []int{1, 90, 100} {
		require.NoError(t, ValidateRefundConcurrencyPercent(value))
	}
}

func TestRefundConcurrencyOpenAI(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		for _, batch := range []bool{false, true} {
			t.Run(fmt.Sprintf("advanced=%v/batch=%v", advanced, batch), func(t *testing.T) {
				group := refundTestGroup(PlatformOpenAI)
				ctx := context.WithValue(context.Background(), ctxkey.Group, group)
				accounts := refundTestAccounts(PlatformOpenAI)
				slots := &refundSlotCache{used: map[int64]int{10: 89}}
				cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:sticky": 10}}
				cfg := &config.Config{}
				cfg.Gateway.Scheduling.LoadBatchEnabled = batch
				cfg.Gateway.Scheduling.StickySessionMaxWaiting = 3
				svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cache: cache, cfg: cfg, concurrencyService: NewConcurrencyService(slots)}
				scheduler := &defaultOpenAIAccountScheduler{service: svc, stats: newOpenAIAccountRuntimeStats()}
				selectAccount := func(session string) *AccountSelectionResult {
					t.Helper()
					if advanced {
						result, _, err := scheduler.Select(ctx, OpenAIAccountScheduleRequest{GroupID: &group.ID, Platform: PlatformOpenAI, SessionHash: session, RequestedModel: "gpt-5.1", RequiredTransport: OpenAIUpstreamTransportAny, DisableStickyEscape: true})
						require.NoError(t, err)
						return result
					}
					result, err := svc.SelectAccountWithLoadAwareness(ctx, &group.ID, session, "gpt-5.1", nil)
					require.NoError(t, err)
					return result
				}
				first := selectAccount("new-unbound-1")
				require.True(t, first.Acquired)
				require.Equal(t, int64(10), first.Account.ID)
				require.Equal(t, 90, slots.limits[len(slots.limits)-1])
				second := selectAccount("new-unbound-2")
				require.True(t, second.Acquired)
				require.Equal(t, int64(20), second.Account.ID)
				sticky := selectAccount("sticky")
				require.True(t, sticky.Acquired)
				require.Equal(t, int64(10), sticky.Account.ID)
				require.Equal(t, 100, slots.limits[len(slots.limits)-1])
				first.ReleaseFunc()
				second.ReleaseFunc()
				sticky.ReleaseFunc()
				require.Equal(t, 89, slots.used[10])
				require.Zero(t, slots.used[20])
				slots.used[10] = 90
				slots.used[20] = 90
				waiting := selectAccount("new-unbound-3")
				require.False(t, waiting.Acquired)
				require.Equal(t, int64(10), waiting.WaitPlan.AccountID)
				require.Equal(t, 90, waiting.WaitPlan.MaxConcurrency)
				slots.used[10] = 100
				stickyWait := selectAccount("sticky")
				require.Equal(t, 100, stickyWait.WaitPlan.MaxConcurrency)
			})
		}
	}
}

func TestRefundConcurrencyGateway(t *testing.T) {
	for _, platform := range []string{PlatformAnthropic, PlatformGemini, PlatformAntigravity} {
		for _, batch := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/batch=%v", platform, batch), func(t *testing.T) {
				group := refundTestGroup(platform)
				group.ModelRoutingEnabled = true
				group.ModelRouting = map[string][]int64{"*": {20}}
				accounts := refundTestAccounts(platform)
				slots := &refundSlotCache{used: map[int64]int{10: 89}}
				cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"sticky": 10}}
				cfg := testConfig()
				cfg.Gateway.Scheduling.LoadBatchEnabled = batch
				cfg.Gateway.Scheduling.StickySessionMaxWaiting = 3
				svc := &GatewayService{accountRepo: &mockAccountRepoForPlatform{accounts: accounts, accountsByID: map[int64]*Account{10: &accounts[1], 20: &accounts[0]}}, groupRepo: &mockGroupRepoForGateway{groups: map[int64]*Group{10: group}}, cache: cache, cfg: cfg, concurrencyService: NewConcurrencyService(slots)}
				ctx := context.WithValue(context.Background(), ctxkey.Group, group)
				selectAccount := func(session string) *AccountSelectionResult {
					t.Helper()
					r, err := svc.SelectAccountWithLoadAwareness(ctx, &group.ID, session, "", nil, "", 0)
					require.NoError(t, err)
					return r
				}
				first := selectAccount("new-1")
				require.Equal(t, int64(10), first.Account.ID)
				require.True(t, first.Acquired)
				second := selectAccount("new-2")
				require.Equal(t, int64(20), second.Account.ID)
				sticky := selectAccount("sticky")
				require.Equal(t, int64(10), sticky.Account.ID)
				require.True(t, sticky.Acquired)
				require.Equal(t, 100, slots.limits[len(slots.limits)-1])
				first.ReleaseFunc()
				second.ReleaseFunc()
				sticky.ReleaseFunc()
				slots.used[10] = 90
				slots.used[20] = 90
				wait := selectAccount("new-3")
				require.Equal(t, 90, wait.WaitPlan.MaxConcurrency)
			})
		}
	}
}

func TestRefundConcurrencyWeightedStickyAndFailure(t *testing.T) {
	g := refundTestGroup(PlatformOpenAI)
	ctx := context.WithValue(context.Background(), refundConcurrencyGroupKey{}, refundConcurrencyGroupContext{id: g.ID, group: g})
	req := OpenAIAccountScheduleRequest{StickyWeighted: true, StickyAccountID: 20, StickyPreviousAccountID: 30}
	for _, tc := range []struct {
		id   int64
		want int
	}{{10, 90}, {20, 100}, {30, 100}} {
		require.Equal(t, tc.want, refundOpenAIConcurrency(ctx, req, &Account{ID: tc.id, Concurrency: 100}))
	}
	slots := &refundSlotCache{used: map[int64]int{}, err: errors.New("redis unavailable")}
	svc := &GatewayService{concurrencyService: NewConcurrencyService(slots)}
	_, err := svc.selectRefundNewRequest(ctx, g, &g.ID, "", []*Account{{ID: 10, Concurrency: 100}})
	require.EqualError(t, err, "redis unavailable")
}

func TestRefundConcurrencyAdminAndAuth(t *testing.T) {
	repo := &groupRepoStubForAdmin{}
	svc := &adminServiceImpl{groupRepo: repo}
	g, err := svc.CreateGroup(context.Background(), &CreateGroupInput{Name: "refund", Platform: PlatformOpenAI, RateMultiplier: 1, RefundConcurrencyEnabled: true})
	require.NoError(t, err)
	require.Equal(t, 90, g.RefundConcurrencyNewRequestPercent)
	require.True(t, g.RefundConcurrencyEnabled)
	g.ID = 10
	repo.getByID = g
	percent := 75
	g, err = svc.UpdateGroup(context.Background(), 10, &UpdateGroupInput{RefundConcurrencyNewRequestPercent: &percent})
	require.NoError(t, err)
	require.Equal(t, 75, g.RefundConcurrencyNewRequestPercent)
	require.True(t, g.RefundConcurrencyEnabled)
	disabled := false
	g, err = svc.UpdateGroup(context.Background(), 10, &UpdateGroupInput{RefundConcurrencyEnabled: &disabled})
	require.NoError(t, err)
	require.False(t, g.RefundConcurrencyEnabled)
	require.Equal(t, 75, g.RefundConcurrencyNewRequestPercent)
	for _, bad := range []int{0, 101} {
		_, err = svc.UpdateGroup(context.Background(), 10, &UpdateGroupInput{RefundConcurrencyNewRequestPercent: &bad})
		require.Error(t, err)
	}
	g.RefundConcurrencyEnabled = true
	g.RefundConcurrencyNewRequestPercent = 75
	copy := cloneGroupForDuplicate(g, "refund-test")
	require.Equal(t, 75, copy.RefundConcurrencyNewRequestPercent)
	require.True(t, copy.RefundConcurrencyEnabled)
	apiSvc := &APIKeyService{}
	snapshot := apiSvc.snapshotFromAPIKey(context.Background(), &APIKey{ID: 1, Group: g, User: &User{ID: 1}})
	restored := apiSvc.snapshotToAPIKey("test", snapshot)
	require.True(t, restored.Group.RefundConcurrencyEnabled)
	require.Equal(t, 75, restored.Group.RefundConcurrencyNewRequestPercent)
}

func TestRefundConcurrencyAdvancedOrderedOverflow(t *testing.T) {
	group := refundTestGroup(PlatformOpenAI)
	group.RefundConcurrencyNewRequestPercent = 75
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	slots := &refundSlotCache{used: map[int64]int{}}
	var accounts []Account
	for id := int64(70); id > 0; id-- {
		account := refundTestAccounts(PlatformOpenAI)[0]
		account.ID = id
		accounts = append(accounts, account)
		if id <= 65 {
			slots.used[id] = 75
		}
	}
	svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cfg: &config.Config{}, concurrencyService: NewConcurrencyService(slots)}
	scheduler := &defaultOpenAIAccountScheduler{service: svc, stats: newOpenAIAccountRuntimeStats()}
	selected, _, err := scheduler.Select(ctx, OpenAIAccountScheduleRequest{GroupID: &group.ID, Platform: PlatformOpenAI, RequestedModel: "gpt-5.1", RequiredTransport: OpenAIUpstreamTransportAny, SubscriptionPriority: true})
	require.NoError(t, err)
	require.True(t, selected.Acquired)
	require.Equal(t, int64(66), selected.Account.ID)
	require.Len(t, slots.ids, 66, "must not truncate ordered filling to Top-K or 64 probes")
	for i, id := range slots.ids {
		require.EqualValues(t, i+1, id)
		require.Equal(t, 75, slots.limits[i])
	}
	selected.ReleaseFunc()
}

func TestRefundConcurrencyPreviousResponseAndWeightedSticky(t *testing.T) {
	for _, weighted := range []bool{false, true} {
		t.Run(fmt.Sprintf("weighted=%v", weighted), func(t *testing.T) {
			group := refundTestGroup(PlatformOpenAI)
			ctx := context.WithValue(context.Background(), ctxkey.Group, group)
			accounts := refundTestAccounts(PlatformOpenAI)
			accounts[0].Extra = map[string]any{"openai_apikey_responses_websockets_v2_enabled": true}
			slots := &refundSlotCache{used: map[int64]int{20: 90}}
			cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:existing": 20}}
			cfg := &config.Config{}
			cfg.Gateway.OpenAIWS.LBTopK = 2
			svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: accounts}, cfg: cfg, cache: cache, concurrencyService: NewConcurrencyService(slots)}
			require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, group.ID, "resp_refund", 20, time.Hour))
			scheduler := &defaultOpenAIAccountScheduler{service: svc, stats: newOpenAIAccountRuntimeStats()}
			req := OpenAIAccountScheduleRequest{GroupID: &group.ID, Platform: PlatformOpenAI, RequestedModel: "gpt-5.1", SessionHash: "existing", RequiredTransport: OpenAIUpstreamTransportAny}
			if weighted {
				req.StickyWeighted = true
				req.StickyAccountID = 20
			} else {
				req.PreviousResponseID = "resp_refund"
			}
			selected, decision, err := scheduler.Select(ctx, req)
			require.NoError(t, err)
			require.True(t, selected.Acquired)
			require.Equal(t, int64(20), selected.Account.ID)
			require.Equal(t, 100, slots.limits[len(slots.limits)-1])
			if weighted {
				require.True(t, decision.StickySessionHit)
			} else {
				require.True(t, decision.StickyPreviousHit)
			}
			selected.ReleaseFunc()
		})
	}
}

func TestRefundConcurrencyDisabledAndGroupIsolation(t *testing.T) {
	group := refundTestGroup(PlatformOpenAI)
	group.RefundConcurrencyEnabled = false
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	slots := &refundSlotCache{used: map[int64]int{}}
	cfg := &config.Config{}
	cfg.Gateway.Scheduling.LoadBatchEnabled = true
	svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: refundTestAccounts(PlatformOpenAI)}, cfg: cfg, concurrencyService: NewConcurrencyService(slots)}
	selected, err := svc.SelectAccountWithLoadAwareness(ctx, &group.ID, "", "gpt-5.1", nil)
	require.NoError(t, err)
	require.Equal(t, int64(20), selected.Account.ID, "disabled policy preserves priority ordering")
	require.Equal(t, 100, slots.limits[0])
	selected.ReleaseFunc()
	group.RefundConcurrencyEnabled = true
	ctx, err = svc.withRefundConcurrencyGroup(ctx, &group.ID)
	require.NoError(t, err)
	require.NotNil(t, refundConcurrencyGroup(ctx))
	otherGroup := int64(11)
	ctx, err = svc.withRefundConcurrencyGroup(ctx, &otherGroup)
	require.NoError(t, err)
	require.Nil(t, refundConcurrencyGroup(ctx), "cross-group routing must not inherit the previous group's policy")
}

func TestRefundConcurrencyModelRoutingKeepsStickyButOrdersNew(t *testing.T) {
	group := refundTestGroup(PlatformAnthropic)
	group.ModelRoutingEnabled = true
	group.ModelRouting = map[string][]int64{"*": {20}}
	accounts := refundTestAccounts(PlatformAnthropic)
	slots := &refundSlotCache{used: map[int64]int{20: 90}}
	cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"existing": 20}}
	svc := &GatewayService{accountRepo: &mockAccountRepoForPlatform{accounts: accounts, accountsByID: map[int64]*Account{10: &accounts[1], 20: &accounts[0]}}, groupRepo: &mockGroupRepoForGateway{groups: map[int64]*Group{10: group}}, cache: cache, cfg: testConfig(), concurrencyService: NewConcurrencyService(slots)}
	ctx := context.WithValue(context.Background(), ctxkey.Group, group)
	for _, tc := range []struct {
		session string
		id      int64
		limit   int
	}{{"new", 10, 90}, {"existing", 20, 100}} {
		selected, err := svc.SelectAccountWithLoadAwareness(ctx, &group.ID, tc.session, "claude-sonnet-4-6", nil, "", 0)
		require.NoError(t, err)
		require.True(t, selected.Acquired)
		require.Equal(t, tc.id, selected.Account.ID)
		require.Equal(t, tc.limit, slots.limits[len(slots.limits)-1])
		selected.ReleaseFunc()
	}
}
