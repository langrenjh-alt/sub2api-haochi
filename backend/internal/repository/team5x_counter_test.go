package repository

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"strconv"
	"testing"
	"time"
)

func TestTeam5xRedisWindows(t *testing.T) {
	mr := miniredis.RunT(t)
	r := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer r.Close()
	c := &tempUnschedCache{rdb: r}
	now := time.Unix(1770000000, 0)
	ms := now.UnixMilli()
	p := service.DefaultTeam5xGuardPolicy()
	count := func(id int64, epoch string, b map[string]service.Team5xSample) service.Team5xCounts {
		t.Helper()
		n, e := c.CountTeam5xGuard(t.Context(), id, epoch, p, b, now)
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	b := map[string]service.Team5xSample{
		"first":   {SeenMS: ms - 60000, FailureMS: ms - 60000},
		"retry":   {SeenMS: ms - 2000, FailureMS: ms - 2000},
		"expired": {SeenMS: ms - 300000, FailureMS: ms - 300000},
	}
	if got := count(1, "a", b); got.Burst429 != 1 || got.BurstTotal != 1 || got.Sustained429 != 2 || got.SustainedTotal != 2 {
		t.Fatalf("bad boundaries %+v", got)
	}
	retry := map[string]service.Team5xSample{"retry": {SeenMS: ms - 1}, "ok": {SeenMS: ms}}
	if got := count(1, "a", retry); got.Burst429 != 1 || got.BurstTotal != 2 || got.LastFailureMS != ms-2000 {
		t.Fatalf("duplicate %+v", got)
	}
	for _, got := range []service.Team5xCounts{count(2, "a", nil), count(1, "b", nil)} {
		if got != (service.Team5xCounts{}) {
			t.Fatal(got)
		}
	}
	p.Revision++
	if got := count(1, "a", nil); got.SustainedTotal != 0 {
		t.Fatal(got)
	}
	for n := range 1030 {
		b[strconv.Itoa(n)] = service.Team5xSample{SeenMS: ms}
	}
	if got := count(1, "a", b); got.SustainedTotal != 1032 || got.Burst429 != 1 {
		t.Fatal(got)
	}
	now = now.Add(301 * time.Second)
	if got := count(1, "a", nil); got != (service.Team5xCounts{}) {
		t.Fatal(got)
	}
	mr.FastForward(12 * time.Minute)
	if len(mr.Keys()) != 0 {
		t.Fatal("leaked counters")
	}
}
