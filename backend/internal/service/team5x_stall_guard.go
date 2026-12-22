package service

import (
	"context"
	"log/slog"
	"time"
)

const Team5xStallGuardExtraKey = "team5x_stall_guard"

// Evaluate completed usage independently of dashboard visits, the 429 switch
// and the per-request path. Never cancel an already-dispatched stream.
type team5xStallWriter interface {
	Team5xStallCandidates(context.Context) ([]int64, error)
	PauseTeam5xStall(context.Context, int64) (hits, total int64, err error)
}

func (g *team5xGuard) watchStalls(ctx context.Context, writer team5xStallWriter) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			op, stop := context.WithTimeout(ctx, 5*time.Second)
			g.evaluateStalls(op, writer)
			stop()
		}
	}
}

func (g *team5xGuard) evaluateStalls(ctx context.Context, writer team5xStallWriter) {
	start := time.Now()
	ids, err := writer.Team5xStallCandidates(ctx)
	if err != nil {
		slog.Warn("team5x.stall_scan_failed", "error", err)
		return
	}
	slog.Info("team5x.stall_scanned", "candidates", len(ids), "duration_ms", time.Since(start).Milliseconds())
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		hits, total, err := writer.PauseTeam5xStall(ctx, id)
		if err != nil {
			slog.Warn("team5x.stall_write_failed", "account_id", id, "error", err)
			continue
		}
		if total == 0 {
			continue
		}
		until := time.Now().Add(team5xTick)
		g.localHolds.Store(id, until)
		g.blocked(&Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, until, Team5xStallGuardExtraKey)
		slog.Warn("team5x.stall_paused", "account_id", id, "hits", hits, "total", total)
	}
}
