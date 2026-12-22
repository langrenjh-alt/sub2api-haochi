package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
)

const (
	team5xTick            = 5 * time.Second
	team5xMaxBatch        = 65536
	Team5xNewAccountGrace = 10 * time.Minute
)

type Team5xGuardHit struct {
	AccountID                                  int64
	Epoch, Rule, TriggeredAt                   string
	Requests, Failures, WindowSeconds, Percent int
	LastFailure                                time.Time
}

// No request contents, customer identifiers or credentials enter the counters.
type Team5xSample struct{ SeenMS, FailureMS int64 }
type Team5xCounts struct {
	BurstTotal, Burst429, SustainedTotal, Sustained429 int
	LastFailureMS                                      int64
}

type team5xPauseWriter interface {
	Team5xGuardCreatedAt(context.Context, []int64) (map[int64]time.Time, error)
	PauseTeam5xGuard(context.Context, Team5xGuardPolicy, Team5xGuardHit) (bool, error)
}
type team5xCounter interface {
	CountTeam5xGuard(context.Context, int64, string, Team5xGuardPolicy, map[string]Team5xSample, time.Time) (Team5xCounts, error)
}
type team5xBinding struct {
	id          int64
	epoch       string
	triggeredAt string
}

func (p Team5xGuardPolicy) match(k team5xBinding, c Team5xCounts, now time.Time) (Team5xGuardHit, bool) {
	hit := Team5xGuardHit{AccountID: k.id, Epoch: k.epoch, TriggeredAt: k.triggeredAt, LastFailure: time.UnixMilli(c.LastFailureMS)}
	if !p.Enabled || c.LastFailureMS <= 0 || hit.LastFailure.After(now) || p.Validate() != nil {
		return hit, false
	}
	qualifies := func(n, bad, percent, seconds int) bool {
		return n > 0 && bad <= n && int64(bad)*100 > int64(n)*int64(percent) && hit.LastFailure.After(now.Add(-time.Duration(seconds)*time.Second))
	}
	switch {
	case p.BurstEnabled && c.Burst429 >= p.BurstMin429 && qualifies(c.BurstTotal, c.Burst429, p.BurstPercent, p.BurstSeconds):
		hit.Rule = "burst"
		hit.Failures = c.Burst429
		hit.Requests = c.BurstTotal
		hit.Percent = p.BurstPercent
		hit.WindowSeconds = p.BurstSeconds
	case p.SustainedEnabled && c.SustainedTotal >= p.SustainedMinRequests && qualifies(c.SustainedTotal, c.Sustained429, p.SustainedPercent, p.RecentSeconds):
		hit.Rule = "sustained"
		hit.Failures = c.Sustained429
		hit.Requests = c.SustainedTotal
		hit.Percent = p.SustainedPercent
		hit.WindowSeconds = p.SustainedSeconds
	default:
		return hit, false
	}
	return hit, true
}

type team5xGuard struct {
	lastReport time.Time
	localHolds sync.Map // team5x guard only, protects queued requests from delayed cache writes
	mu         sync.Mutex
	batch      map[team5xBinding]map[string]Team5xSample
	size       int
	overflow   bool
	watch      map[team5xBinding]time.Time
	settings   *SettingService
	counter    team5xCounter
	writer     team5xPauseWriter
	blocked    func(*Account, time.Time, string)
	cancel     context.CancelFunc
	done       chan struct{}
}

func startTeam5xGuard(s *RateLimitService) *team5xGuard {
	if s == nil || s.settingService == nil {
		return nil
	}
	c, ok := s.tempUnschedCache.(team5xCounter)
	if !ok {
		return nil
	}
	w, ok := s.accountRepo.(team5xPauseWriter)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &team5xGuard{counter: c, writer: w, settings: s.settingService, blocked: s.notifyAccountSchedulingBlocked,
		cancel: cancel, done: make(chan struct{}), batch: make(map[team5xBinding]map[string]Team5xSample), watch: make(map[team5xBinding]time.Time)}
	var workers sync.WaitGroup
	if sw, ok := w.(team5xStallWriter); ok {
		workers.Add(1)
		go func() {
			defer workers.Done()
			g.watchStalls(ctx, sw)
		}()
	}
	go func() {
		defer close(g.done)
		defer workers.Wait()
		tick := time.NewTicker(team5xTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				op, stop := context.WithTimeout(ctx, 4*time.Second)
				g.flush(op)
				stop()
			}
		}
	}()
	return g
}

func team5xTraffic(ctx context.Context, a *Account) bool {
	if ctx == nil || a == nil || a.ID <= 0 || a.Platform != PlatformOpenAI || a.Type != AccountTypeOAuth || a.IsShadow() {
		return false
	}
	group := gatewayTokenRequestBillingGroupFromContext(ctx)
	if group == nil {
		group, _ = ctx.Value(ctxkey.Group).(*Group)
	}
	return group != nil && group.ID == team5xGuardGroupID && group.Platform == PlatformOpenAI && strings.EqualFold(strings.TrimSpace(group.Name), "team5x")
}

func (s *OpenAIGatewayService) observeTeam5xResponse(ctx context.Context, a *Account, status int) {
	if s == nil || s.team5xGuard == nil || !team5xTraffic(ctx, a) {
		return
	}
	if !(status >= 200 && status < 300 || status == 429 || status >= 500 && status < 600) {
		return
	}
	id, _ := ctx.Value(ctxkey.Group429RequestID).(string)
	if id == "" || len(id) > 160 {
		return
	}
	marker, _ := a.Extra[Team5xGuardExtraKey].(map[string]any)
	triggered, _ := marker["triggered_at"].(string)
	s.team5xGuard.add(team5xBinding{id: a.ID, epoch: Group429Epoch(a), triggeredAt: triggered}, id, status == 429)
}

// Swapping the bounded batch every five seconds keeps Redis/SQL off the
// response path. A partial batch must never be used to justify a pause.
func (g *team5xGuard) add(k team5xBinding, id string, failed bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.overflow {
		return
	}
	m := g.batch[k]
	if m == nil {
		m = make(map[string]Team5xSample)
		g.batch[k] = m
	}
	sample, ok := m[id]
	if !ok {
		if g.size >= team5xMaxBatch {
			g.overflow = true
			return
		}
		g.size++
	}
	sample.SeenMS = time.Now().UnixMilli()
	if failed {
		sample.FailureMS = sample.SeenMS
	}
	m[id] = sample
}

// Samples are timestamped at millisecond resolution. Start counting on the
// first whole millisecond at or after expiry. A successful retry can cross the
// boundary without its earlier 429 becoming eligible.
func trimTeam5xGrace(m map[string]Team5xSample, created, now time.Time) bool {
	until := created.Add(Team5xNewAccountGrace)
	if created.IsZero() || now.Before(until) {
		return false
	}
	if now.Sub(until) >= 10*time.Minute {
		// Both rolling windows are bounded to 600 seconds.
		return true
	}
	cutoff := until.Add(time.Millisecond - 1).UnixMilli()
	for id, s := range m {
		if s.SeenMS < cutoff {
			delete(m, id)
		} else if s.FailureMS > 0 && s.FailureMS < cutoff {
			s.FailureMS = 0
			m[id] = s
		}
	}
	return true
}

func (g *team5xGuard) flush(ctx context.Context) {
	g.mu.Lock()
	batch, overflow, now := g.batch, g.overflow, time.Now()
	g.batch = make(map[team5xBinding]map[string]Team5xSample)
	g.size = 0
	g.overflow = false
	g.mu.Unlock()
	g.localHolds.Range(func(key, value any) bool {
		if !now.Before(value.(time.Time)) {
			g.localHolds.Delete(key)
		}
		return true
	})
	if overflow {
		slog.Warn("team5x.guard_batch_skipped")
		return
	}
	for k, until := range g.watch {
		if !until.After(now) {
			delete(g.watch, k)
			continue
		}
		if _, ok := batch[k]; !ok {
			batch[k] = nil
		}
	}
	if len(batch) == 0 {
		return
	}
	p, _, err := g.settings.readTeam5xGuard(ctx)
	if err != nil {
		slog.Warn("team5x.guard_policy_unavailable")
		return
	}
	if !p.Enabled {
		clear(g.watch)
		return
	}
	if p.NewAccountGraceEnabled {
		// One indexed read per active tick, including watch-only accounts.
		// Cached scheduling projections can omit account creation timestamps.
		ids := make([]int64, 0, len(batch))
		for k := range batch {
			ids = append(ids, k.id)
		}
		created, err := g.writer.Team5xGuardCreatedAt(ctx, ids)
		if err != nil {
			slog.Warn("team5x.guard_creation_times_unavailable")
			return
		}
		for k, m := range batch {
			if !trimTeam5xGrace(m, created[k.id], now) {
				delete(g.watch, k)
				delete(batch, k)
			}
		}
	}
	requests, observed := 0, 0
	for k, m := range batch {
		if ctx.Err() != nil {
			break
		}
		c, err := g.counter.CountTeam5xGuard(ctx, k.id, k.epoch+"|"+k.triggeredAt, p, m, now)
		if err != nil {
			slog.Warn("team5x.guard_count_failed", "account_id", k.id)
			continue
		}
		requests += len(m)
		if len(m) > 0 {
			observed++
		}
		if c.LastFailureMS > 0 {
			g.watch[k] = time.UnixMilli(c.LastFailureMS).Add(time.Duration(max(p.BurstSeconds, p.RecentSeconds)) * time.Second)
		}
		hit, ok := p.match(k, c, now)
		if !ok {
			continue
		}
		saved, err := g.writer.PauseTeam5xGuard(ctx, p, hit)
		if err != nil {
			slog.Warn("team5x.guard_pause_failed", "account_id", k.id)
			continue
		}
		if !saved {
			continue
		}
		delete(g.watch, k)
		until := now.Add(time.Duration(p.PauseMinutes) * time.Minute)
		g.localHolds.Store(k.id, time.Now().Add(team5xTick))
		g.blocked(&Account{ID: k.id, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, until, "team5x_429_guard")
		slog.Warn("team5x.guard_paused", "account_id", k.id, "rule", hit.Rule, "upstream_429", hit.Failures, "requests", hit.Requests, "pause_minutes", p.PauseMinutes)
	}
	if observed > 0 && now.Sub(g.lastReport) >= 5*time.Minute {
		g.lastReport = now
		slog.Info("team5x.guard_observed", "accounts", observed, "unique_in_batch", requests, "revision", p.Revision)
	}
}

var errTeam5xDispatchBlocked = errors.New("team5x account paused before dispatch")

// A queued request, retry or new WebSocket turn may still hold an old copy of
// the account. Do not interrupt a response already being streamed.
func (s *OpenAIGatewayService) team5xDispatchBlocked(ctx context.Context, a *Account) bool {
	if s == nil || s.team5xGuard == nil || !team5xTraffic(ctx, a) {
		return false
	}
	off := func(ac *Account) bool {
		return ac != nil && (ac.ManualSchedulable != nil && !*ac.ManualSchedulable || ac.IsRateLimitMonitorPaused(time.Now()))
	}
	if until, ok := s.team5xGuard.localHolds.Load(a.ID); ok && time.Now().Before(until.(time.Time)) {
		return true
	}
	if off(a) {
		return true
	}
	if s.schedulerSnapshot == nil {
		return false
	}
	latest, err := s.schedulerSnapshot.GetAccount(ctx, a.ID)
	if err != nil || latest == nil {
		return s.isOpenAIAccountRuntimeBlocked(a)
	}
	return off(latest) || !latest.Schedulable
}
