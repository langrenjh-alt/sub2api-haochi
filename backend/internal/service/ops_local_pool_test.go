package service

import "testing"

func TestLocalRedisPoolSnapshot(t *testing.T) {
	s := &OpsService{}
	m := &OpsSystemMetricsSnapshot{RedisPoolSize: intPtr(512)}
	s.attachLocalRedisPool(m)
	if m.RedisPoolSize != nil {
		t.Fatal("unknown capacity from another worker")
	}
	s.localRedisPool = func() (int, int, int, int, int) { return 492, 492, 512, 0, 3 }
	s.attachLocalRedisPool(m)
	if !m.RedisPoolLocal || *m.RedisConnTotal != 492 || *m.RedisConnIdle != 492 || *m.RedisPoolSize != 512 || *m.RedisPendingRequests != 0 || *m.RedisPoolTimeouts != 3 {
		t.Fatalf("wrong pool data: %+v", m)
	}
}
