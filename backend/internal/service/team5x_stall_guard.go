package service

import (
	"context"
	"log/slog"
	"time"
)

const Team5xStallGuardExtraKey = "team5x_stall_guard"
const team5xStallInterval = 30 * time.Second

// ResumeAt identifies the start of this monitoring period. A round before a
// manual release cannot confirm a round after it, even on a busy account.
type Team5xStallCandidate struct {
	AccountID int64
	ResumeAt  string
}

type Team5xStallScan struct {
	Policy   Team5xStallPolicy
	Revision string
}

// Evaluate completed usage independently of dashboard visits, the 429 switch
// and the per-request path. Never cancel an already-dispatched stream.
type team5xStallWriter interface {
	Team5xStallSettings(context.Context) (Team5xStallPolicy, string, error)
	Team5xStallCandidates(context.Context, Team5xStallScan) ([]Team5xStallCandidate, error)
	ApplyTeam5xStall(context.Context, Team5xStallScan, Team5xStallCandidate) (hits, total int64, err error)
}

// Owned by the scan goroutine. A restart or a missed scan starts over. Only
// the current round's candidates survive, never customer or request data.
type team5xStreaks struct {
	scan   Team5xStallScan
	at     time.Time
	counts map[Team5xStallCandidate]int
}

func (g *team5xGuard) watchStalls(ctx context.Context, writer team5xStallWriter) {
	var streaks team5xStreaks
	tick := time.NewTicker(team5xStallInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			op, stop := context.WithTimeout(ctx, 5*time.Second)
			g.evaluateStalls(op, writer, &streaks, time.Now())
			stop()
		}
	}
}

func (g *team5xGuard) evaluateStalls(ctx context.Context, writer team5xStallWriter, streaks *team5xStreaks, start time.Time) {
	prev := *streaks
	*streaks = team5xStreaks{}
	policy, rev, err := writer.Team5xStallSettings(ctx)
	if err != nil || !policy.Valid() {
		slog.Warn("team5x.stall_policy_failed", "error", err)
		return
	}
	if !policy.Enabled {
		return
	}
	scan := Team5xStallScan{Policy: policy, Revision: rev}
	ids, err := writer.Team5xStallCandidates(ctx, scan)
	if err != nil || ctx.Err() != nil {
		slog.Warn("team5x.stall_scan_failed", "error", err)
		return
	}
	elapsed := start.Sub(prev.at)
	if prev.scan != scan || elapsed < team5xStallInterval/2 || elapsed > team5xStallInterval*3/2 {
		prev.counts = nil
	}
	next := make(map[Team5xStallCandidate]int, len(ids))
	ready := make([]Team5xStallCandidate, 0, len(ids))
	for _, c := range ids {
		if c.AccountID <= 0 || next[c] != 0 {
			continue
		}
		next[c] = prev.counts[c] + 1
		if next[c] >= policy.Consecutive {
			ready = append(ready, c)
		}
	}
	*streaks = team5xStreaks{scan: scan, at: start, counts: next}
	slog.Info("team5x.stall_scanned", "candidates", len(next), "confirmed", len(ready), "consecutive", policy.Consecutive, "action", policy.Action, "duration_ms", time.Since(start).Milliseconds())
	for _, c := range ready {
		if ctx.Err() != nil {
			return
		}
		id := c.AccountID
		hits, total, err := writer.ApplyTeam5xStall(ctx, scan, c)
		delete(next, c) // failed revalidation also needs a fresh streak
		if err != nil {
			slog.Warn("team5x.stall_write_failed", "account_id", id, "error", err)
			continue
		}
		if total == 0 {
			continue
		}
		if policy.Action == Team5xStallActionDeprioritize {
			slog.Warn("team5x.stall_deprioritized", "account_id", id, "hits", hits, "total", total)
			continue
		}
		until := time.Now().Add(team5xTick)
		g.localHolds.Store(id, until)
		g.blocked(&Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, until, Team5xStallGuardExtraKey)
		slog.Warn("team5x.stall_paused", "account_id", id, "hits", hits, "total", total)
	}
}
