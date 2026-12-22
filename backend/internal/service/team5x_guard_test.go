package service

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"strconv"
	"sync"
	"testing"
	"time"
)

type guardTestSettings struct{ *smartWSSettingsStub }

func (s guardTestSettings) CompareAndSwapGroup429AutoPause(ctx context.Context, id int64, key string, prior *string, next string) (bool, error) {
	if id != 2 || key != Team5xGuardSettingKey {
		return false, errors.New("wrong scope")
	}
	return s.CompareAndSwapGroupSmartWS(ctx, id, key, prior, next)
}

type guardTestGroup struct{ name string }

func (g guardTestGroup) GetByID(context.Context, int64) (*Group, error) {
	return &Group{ID: 2, Name: g.name, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true}, nil
}
func guardFixture() (*SettingService, *smartWSSettingsStub) {
	r := &smartWSSettingsStub{values: map[string]string{}}
	return &SettingService{settingRepo: guardTestSettings{r}, defaultSubGroupReader: guardTestGroup{"team5x"}}, r
}
func TestTeam5xRuleSettings(t *testing.T) {
	ctx := t.Context()
	s, r := guardFixture()
	p, e := s.GetTeam5xGuard(ctx)
	if e != nil || p != DefaultTeam5xGuardPolicy() || len(r.values) != 0 {
		t.Fatal(p, e)
	}
	p.BurstPercent = 87
	p.SustainedMinRequests = 125
	p.SustainedSeconds = 244
	p.PauseMinutes = 7
	p.NewAccountGraceEnabled = true
	updated, e := s.UpdateTeam5xGuard(ctx, p)
	if e != nil || updated.Revision != 1 {
		t.Fatal(e, updated)
	}
	if _, e = s.UpdateTeam5xGuard(ctx, p); !errors.Is(e, ErrGroup429AutoPauseConflict) {
		t.Fatal("stale update", e)
	}
	if got, e := s.GetTeam5xGuard(ctx); e != nil || got != updated {
		t.Fatal("read-back", e, got)
	}
	raw, _ := json.Marshal(updated)
	for _, test := range []string{"enabled", "revision", "recent_seconds", "burst_percent", "burst_enabled", "new_account_grace_enabled"} {
		var obj map[string]any
		json.Unmarshal(raw, &obj)
		obj[test] = nil
		b, _ := json.Marshal(obj)
		if _, e := DecodeTeam5xGuardPolicy(b); e == nil {
			t.Fatal(test)
		}
		delete(obj, test)
		b, _ = json.Marshal(obj)
		if _, e := DecodeTeam5xGuardPolicy(b); e == nil {
			t.Fatal(test)
		}
	}
	if _, e := DecodeTeam5xGuardPolicy(append(raw, raw...)); e == nil {
		t.Fatal("trailing")
	}
	r.values[Team5xGuardSettingKey] = "{}"
	if got, e := s.GetTeam5xGuard(ctx); e == nil || got.Enabled {
		t.Fatal("invalid settings accepted")
	}
	s.defaultSubGroupReader = guardTestGroup{"another group"}
	if _, e = s.GetTeam5xGuard(ctx); !errors.Is(e, ErrGroupNotFound) {
		t.Fatal("wrong group")
	}
	for i, f := range []func(*Team5xGuardPolicy){
		func(p *Team5xGuardPolicy) { p.BurstSeconds = 9 }, func(p *Team5xGuardPolicy) { p.BurstMin429 = 0 },
		func(p *Team5xGuardPolicy) { p.SustainedMinRequests = 10001 }, func(p *Team5xGuardPolicy) { p.SustainedPercent = 100 },
		func(p *Team5xGuardPolicy) { p.RecentSeconds = p.SustainedSeconds + 1 }, func(p *Team5xGuardPolicy) { p.PauseMinutes = 0 },
		func(p *Team5xGuardPolicy) { p.BurstEnabled = false; p.SustainedEnabled = false },
	} {
		q := p
		f(&q)
		if q.Validate() == nil {
			t.Fatal("invalid input", i)
		}
	}
}

func TestTeam5xRuleWindows(t *testing.T) {
	now := time.Unix(1770000000, 0)
	p := DefaultTeam5xGuardPolicy()
	for i, x := range []struct {
		n, b, long, lb, age int
		rule                string
	}{
		{40, 35, 40, 35, 0, "burst"}, {60, 30, 60, 30, 0, ""}, {59, 30, 100, 30, 0, "burst"},
		{40, 29, 100, 29, 0, ""}, {2, 1, 30, 20, 59, "sustained"}, {1, 1, 30, 20, 60, ""},
		{3, 3, 19, 19, 0, ""}, {2, 2, 20, 10, 1, ""}, {1, 1, 20, 11, 0, "sustained"},
		{222, 186, 222, 186, 0, "burst"}, {377, 326, 377, 326, 0, "burst"},
	} {
		c := Team5xCounts{x.n, x.b, x.long, x.lb, now.UnixMilli() - int64(x.age)*1000}
		h, ok := p.match(team5xBinding{id: 1, epoch: "0"}, c, now)
		if ok != (x.rule != "") || x.rule != h.Rule {
			t.Fatalf("%d %+v %v", i, h, ok)
		}
	}
	p.BurstEnabled = false
	c := Team5xCounts{31, 31, 110, 31, now.UnixMilli()}
	if _, ok := p.match(team5xBinding{}, c, now); ok {
		t.Fatal("disabled burst fired")
	}
	p.SustainedPercent = 25
	if h, ok := p.match(team5xBinding{}, c, now); !ok || h.Rule != "sustained" {
		t.Fatal(h)
	}
	p.Enabled = false
	if _, ok := p.match(team5xBinding{}, c, now); ok {
		t.Fatal("master off")
	}
}

func TestTeam5xLegacySettings(t *testing.T) {
	s, r := guardFixture()
	raw := `{"enabled":false,"burst_enabled":false,"burst_seconds":60,"burst_min_429":30,"burst_percent":50,"sustained_enabled":false,"sustained_seconds":300,"sustained_min_requests":20,"sustained_percent":50,"recent_seconds":60,"pause_minutes":1,"revision":2}`
	r.values[Team5xGuardSettingKey] = raw
	p, err := s.GetTeam5xGuard(t.Context())
	if err != nil || p.NewAccountGraceEnabled || p.Revision != 2 || p.Enabled || p.PauseMinutes != 1 {
		t.Fatal(p, err)
	}
	if _, err := DecodeTeam5xGuardPolicy([]byte(raw)); err == nil {
		t.Fatal("an old client must reload before saving")
	}
	p.NewAccountGraceEnabled = true
	got, err := s.UpdateTeam5xGuard(t.Context(), p)
	p.Revision++
	if err != nil || got != p {
		t.Fatal(got, err)
	}
}

func TestTeam5xGraceBoundary(t *testing.T) {
	cutoff := time.Unix(1770000000, 0)
	at := cutoff.UnixMilli()
	created := cutoff.Add(-10 * time.Minute)
	if trimTeam5xGrace(nil, created, cutoff.Add(-time.Nanosecond)) ||
		trimTeam5xGrace(nil, time.Time{}, cutoff) {
		t.Fatal("new or missing account should not be watched")
	}
	m := map[string]Team5xSample{
		"early": {at - 1, at - 1}, "ok": {at - 1, 0}, "retry": {at, at - 1}, "exact": {at, at},
	}
	if !trimTeam5xGrace(m, created, cutoff) || len(m) != 2 || m["retry"] != (Team5xSample{at, 0}) || m["exact"].FailureMS != at {
		t.Fatal(m)
	}
	trimTeam5xGrace(m, created.Add(time.Microsecond), cutoff.Add(time.Second))
	if len(m) != 0 {
		t.Fatal("sub-millisecond boundary rounded down", m)
	}
}

type guardTestStore struct {
	hits    []Team5xGuardHit
	created map[int64]time.Time
	lookups int
}

func (f *guardTestStore) Team5xGuardCreatedAt(_ context.Context, _ []int64) (map[int64]time.Time, error) {
	f.lookups++
	return f.created, nil
}

func TestTeam5xGraceBothRules(t *testing.T) {
	for _, rule := range []string{"burst", "sustained"} {
		t.Run(rule, func(t *testing.T) {
			s, _ := guardFixture()
			p := DefaultTeam5xGuardPolicy()
			p.BurstEnabled, p.SustainedEnabled = rule == "burst", rule == "sustained"
			p.NewAccountGraceEnabled = true
			saved, err := s.UpdateTeam5xGuard(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			f := &guardTestStore{created: map[int64]time.Time{1: now, 2: now.Add(-11 * time.Minute), 3: now.Add(-601 * time.Second)}}
			g := &team5xGuard{settings: s, counter: f, writer: f, watch: map[team5xBinding]time.Time{}, blocked: func(*Account, time.Time, string) {}}
			send := func() {
				g.batch = make(map[team5xBinding]map[string]Team5xSample)
				for id := int64(1); id <= 3; id++ {
					m := make(map[string]Team5xSample)
					for i := range 35 {
						at := now.UnixMilli()
						if id == 3 && i > 0 {
							at -= 2000
						}
						m[strconv.Itoa(i)] = Team5xSample{at, at}
					}
					g.batch[team5xBinding{id: id, epoch: "0"}] = m
				}
				g.flush(t.Context())
			}
			send()
			if f.lookups != 1 || len(f.hits) != 1 || f.hits[0].AccountID != 2 || f.hits[0].Rule != rule {
				t.Fatal(f)
			}
			saved.NewAccountGraceEnabled = false
			if _, err := s.UpdateTeam5xGuard(t.Context(), saved); err != nil {
				t.Fatal(err)
			}
			send()
			if f.lookups != 1 || len(f.hits) != 4 {
				t.Fatal(f)
			}
		})
	}
}

func (f *guardTestStore) CountTeam5xGuard(_ context.Context, _ int64, _ string, _ Team5xGuardPolicy, m map[string]Team5xSample, _ time.Time) (Team5xCounts, error) {
	c := Team5xCounts{}
	for _, v := range m {
		c.BurstTotal++
		if v.FailureMS != 0 {
			c.Burst429++
			if v.FailureMS > c.LastFailureMS {
				c.LastFailureMS = v.FailureMS
			}
		}
	}
	c.SustainedTotal = c.BurstTotal
	c.Sustained429 = c.Burst429
	return c, nil
}
func (f *guardTestStore) PauseTeam5xGuard(_ context.Context, _ Team5xGuardPolicy, h Team5xGuardHit) (bool, error) {
	f.hits = append(f.hits, h)
	return true, nil
}
func TestTeam5xEndToEnd(t *testing.T) {
	s, _ := guardFixture()
	f := &guardTestStore{}
	blocks := 0
	g := &team5xGuard{settings: s, counter: f, writer: f, batch: map[team5xBinding]map[string]Team5xSample{}, watch: map[team5xBinding]time.Time{}, blocked: func(a *Account, until time.Time, reason string) { blocks++ }}
	gw := &OpenAIGatewayService{team5xGuard: g}
	group, _ := s.defaultSubGroupReader.GetByID(t.Context(), 2)
	ctx := context.WithValue(t.Context(), ctxkey.Group, group)
	a := &Account{ID: 12, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Schedulable: true}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := context.WithValue(ctx, ctxkey.Group429RequestID, strconv.Itoa(i))
			gw.observeTeam5xResponse(req, a, 200)
			if i < 35 {
				for range 5 {
					gw.observeTeam5xResponse(req, a, 429)
				}
			}
			gw.observeTeam5xResponse(context.WithValue(req, ctxkey.Group, &Group{ID: 3, Platform: PlatformOpenAI, Name: "team5x"}), a, 429)
			gw.observeTeam5xResponse(context.WithValue(req, ctxkey.Group429RequestID, "bad"+strconv.Itoa(i)), a, 400)
		}()
	}
	wg.Wait()
	gw.observeTeam5xResponse(ctx, a, 429)
	if g.size != 40 {
		t.Fatal(g.size)
	}
	g.flush(ctx)
	g.flush(ctx)
	if blocks != 1 || len(f.hits) != 1 || f.hits[0].Requests != 40 || f.hits[0].Failures != 35 || f.hits[0].Rule != "burst" {
		t.Fatal(blocks, f.hits)
	}
	a.MarkManualScheduling(false)
	if !gw.team5xDispatchBlocked(ctx, a) || !gw.Group429AccountStopped(ctx, a) {
		t.Fatal("manual stop ignored")
	}
	a.MarkManualScheduling(true)
	until := time.Now().Add(time.Minute)
	a.RateLimitMonitorUntil = &until
	if !gw.team5xDispatchBlocked(ctx, a) {
		t.Fatal("active pause ignored")
	}
}
