package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestRefundConcurrencyRedisAtomicReserve(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := NewConcurrencyCache(client, 15, 900)
	ctx := context.Background()
	group := &service.Group{RefundConcurrencyEnabled: true, RefundConcurrencyNewRequestPercent: 90}
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := cache.AcquireAccountSlot(ctx, 10, group.RefundNewRequestConcurrency(100), fmt.Sprintf("new-%d", i))
			if err != nil {
				t.Error(err)
				return
			}
			if ok {
				admitted.Add(1)
			}
		}(i)
	}
	wg.Wait()
	require.EqualValues(t, 90, admitted.Load())
	for i := 0; i < 10; i++ {
		ok, err := cache.AcquireAccountSlot(ctx, 10, 100, fmt.Sprintf("sticky-%d", i))
		require.NoError(t, err)
		require.True(t, ok)
	}
	ok, err := cache.AcquireAccountSlot(ctx, 10, 100, "sticky-full")
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, cache.ReleaseAccountSlot(ctx, 10, "sticky-0"))
	ok, err = cache.AcquireAccountSlot(ctx, 10, 90, "new-still-blocked")
	require.NoError(t, err)
	require.False(t, ok)
	ok, err = cache.AcquireAccountSlot(ctx, 10, 100, "sticky-refill")
	require.NoError(t, err)
	require.True(t, ok)
	t.Log("new=90; sticky=10; total=100; new blocked in reserve; sticky refill succeeds")
}

func TestGroupRefundConcurrencyEntityMapping(t *testing.T) {
	group := groupEntityToService(&dbent.Group{ID: 10, RefundConcurrencyEnabled: true, RefundConcurrencyNewRequestPercent: 75})
	require.True(t, group.RefundConcurrencyEnabled)
	require.Equal(t, 75, group.RefundConcurrencyNewRequestPercent)
}
