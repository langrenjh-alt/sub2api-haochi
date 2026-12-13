package repository

import (
	"fmt"
	"github.com/imroc/req/v3"
	"sync"
	"testing"
	"time"
)

func emptySharedClients(t *testing.T) {
	t.Helper()
	sharedReqClients.Range(func(k, v any) bool { sharedReqClients.Delete(k); return true })
	sharedReqClientLastPrune.Store(0)
	t.Cleanup(func() {
		sharedReqClients.Range(func(k, v any) bool { sharedReqClients.Delete(k); return true })
		sharedReqClientLastPrune.Store(0)
	})
}
func TestSmartWSClientIdleReclamation(t *testing.T) {
	emptySharedClients(t)
	now := time.Now()
	old := &sharedReqClientEntry{client: req.C()}
	old.lastUsed.Store(now.Add(-11 * time.Minute).UnixNano())
	fresh := &sharedReqClientEntry{client: req.C()}
	fresh.lastUsed.Store(now.UnixNano())
	sharedReqClients.Store("old", old)
	sharedReqClients.Store("fresh", fresh)
	pruneSharedReqClients(now, true)
	if _, ok := sharedReqClients.Load("old"); ok {
		t.Fatal("idle entry retained")
	}
	if _, ok := sharedReqClients.Load("fresh"); !ok {
		t.Fatal("hot entry removed")
	}
	t.Log("idle_entries_removed=1; hot_entry_retained=true")
}
func TestSmartWSClientCacheCapacityReclamation(t *testing.T) {
	emptySharedClients(t)
	now := time.Now()
	client := req.C()
	for i := 0; i < sharedReqClientCapacity+4; i++ {
		e := &sharedReqClientEntry{client: client}
		e.lastUsed.Store(now.Add(time.Duration(i) * time.Nanosecond).UnixNano())
		sharedReqClients.Store(fmt.Sprint(i), e)
	}
	pruneSharedReqClients(now, true)
	count := 0
	sharedReqClients.Range(func(k, v any) bool { count++; return true })
	if count != sharedReqClientCapacity {
		t.Fatalf("remaining=%d", count)
	}
}
func TestSmartWSConcurrentClientReuse(t *testing.T) {
	emptySharedClients(t)
	var wg sync.WaitGroup
	clients := make(chan *req.Client, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, e := getSharedReqClient(reqClientOptions{Timeout: time.Second})
			if e != nil {
				t.Error(e)
				return
			}
			clients <- c
		}()
	}
	wg.Wait()
	close(clients)
	var first *req.Client
	for c := range clients {
		if first == nil {
			first = c
		} else if first != c {
			t.Fatal("duplicate shared client")
		}
	}
}
