package service

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// GroupIPRotationStore rotates a bounded batch and commits the scheduling
// invalidations together with account bindings. Persistent schedules and a
// database transaction lock make additional application replicas harmless.
type GroupIPRotationStore interface {
	Rotate(context.Context, int) (GroupIPRotationResult, error)
}

type GroupIPRotationResult struct {
	Rotated int
	Skipped int
}

type GroupIPRotationRunner struct {
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func ProvideGroupIPRotationRunner(store GroupIPRotationStore) *GroupIPRotationRunner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &GroupIPRotationRunner{cancel: cancel, done: make(chan struct{})}
	go r.loop(ctx, store)
	return r
}

func (r *GroupIPRotationRunner) Stop() {
	if r == nil {
		return
	}
	r.once.Do(r.cancel)
	<-r.done
}

func (r *GroupIPRotationRunner) loop(ctx context.Context, store GroupIPRotationStore) {
	defer close(r.done)
	const batchSize = 200
	for {
		if ctx.Err() != nil {
			return
		}
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, err := store.Rotate(runCtx, batchSize)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("group IP rotation", "error", err)
		} else if result.Rotated > 0 {
			slog.Info("group IP rotation", "rotated", result.Rotated, "skipped", result.Skipped)
		}
		// Drain a large group's due accounts without adding five seconds for
		// every batch. A failed batch always backs off, even if a store returns
		// partial counters with its error; cancellation is checked above.
		if err == nil && result.Rotated+result.Skipped >= batchSize {
			continue
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
