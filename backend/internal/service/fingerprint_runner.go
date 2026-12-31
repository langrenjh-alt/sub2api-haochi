package service

import (
	"context"
	"log/slog"
	"sync"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
)

// Other groups retain the original 16 slots. Team5x has its own independent
// upper bounds, enforced against live database leases across all replicas.
const (
	FingerprintSharedSlots  = 16
	FingerprintTeam5xSlots  = 32
	FingerprintRecheckSlots = 32
)

type FingerprintJob struct {
	AccountID, GroupID int64
	Model, Lease       string
	Team5x, Recheck    bool
	RecheckFailures    int
	StartedAt          time.Time
}
type fingerprintJob = FingerprintJob
type FingerprintPoint struct {
	fp.Verdict
	At             time.Time  `json:"at"`
	Attempts       int        `json:"attempts,omitempty"`
	RetryNotBefore *time.Time `json:"-"`
}
type FingerprintTrack struct {
	GroupID   int64              `json:"group_id"`
	GroupName string             `json:"group_name"`
	Model     string             `json:"model"`
	Held      bool               `json:"held"`
	History   []FingerprintPoint `json:"history"`
}
type FingerprintStore interface {
	Reconcile(context.Context) error
	Claim(context.Context, int) ([]FingerprintJob, error)
	Owns(context.Context, FingerprintJob) (bool, error)
	Finish(context.Context, FingerprintJob, FingerprintPoint) error
	History(context.Context, []int64) (map[int64][]FingerprintTrack, error)
}

// FingerprintTransport owns a separate HTTP pool; it never borrows a gateway slot.
type FingerprintTransport struct{ HTTPUpstream }

type FingerprintRunner struct {
	store     FingerprintStore
	accounts  AccountRepository
	tokens    *OpenAITokenProvider
	transport FingerprintTransport
	profiles  *TLSFingerprintProfileService
	plugins   *PluginManager
	cancel    context.CancelFunc
	done      chan struct{}
}

func ProvideFingerprintRunner(store FingerprintStore, accounts AccountRepository, tokens *OpenAITokenProvider, transport FingerprintTransport, profiles *TLSFingerprintProfileService, plugins *PluginManager) *FingerprintRunner {
	ctx, cancel := context.WithCancel(context.Background())
	r := &FingerprintRunner{store: store, accounts: accounts, tokens: tokens, transport: transport, profiles: profiles, plugins: plugins, cancel: cancel, done: make(chan struct{})}
	go r.loop(ctx)
	return r
}
func (r *FingerprintRunner) Stop() { r.cancel(); <-r.done }
func (r *FingerprintRunner) loop(ctx context.Context) {
	defer close(r.done)
	const parallel = FingerprintSharedSlots + FingerprintTeam5xSlots + FingerprintRecheckSlots
	available := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	defer wg.Wait()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var reconciled time.Time
	for {
		if ctx.Err() != nil {
			return
		}
		if time.Since(reconciled) >= 15*time.Second {
			if err := r.store.Reconcile(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("fingerprint reconcile", "error", err)
			}
			reconciled = time.Now()
		}
		if n := parallel - len(available); n > 0 {
			jobs, err := r.store.Claim(ctx, n)
			if err != nil && ctx.Err() == nil {
				slog.Warn("fingerprint claim", "error", err)
			}
			for _, j := range jobs {
				available <- struct{}{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-available }()
					defer r.abandon(j)
					jobCtx, cancel := context.WithTimeout(ctx, fingerprintJobTimeout)
					defer cancel()
					var retryNotBefore *time.Time
					v, attempts := runFingerprintAttempts(jobCtx, func(c context.Context) (bool, error) { return r.store.Owns(c, j) }, func(c context.Context) (fp.Verdict, time.Duration) {
						v, delay := r.probe(c, j)
						retryNotBefore = nil
						if delay > 0 {
							at := time.Now().Add(delay)
							retryNotBefore = &at
						}
						return v, delay
					}, waitFingerprintBackoff)
					if ctx.Err() != nil || attempts == 0 {
						return
					}
					if jobCtx.Err() != nil {
						v = fp.Verdict{Status: fp.Unknown, Reason: "timeout"}
					}
					if err := r.store.Finish(ctx, j, FingerprintPoint{Verdict: v, Attempts: attempts, RetryNotBefore: retryNotBefore, At: time.Now().UTC()}); err != nil && ctx.Err() == nil {
						slog.Warn("fingerprint save", "group", j.GroupID, "account", j.AccountID, "error", err)
					}
				}()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *FingerprintRunner) abandon(j FingerprintJob) {
	if store, ok := r.store.(interface {
		Abandon(context.Context, FingerprintJob) error
	}); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := store.Abandon(ctx, j); err != nil {
			slog.Warn("fingerprint lease release", "error", err)
		}
	}
}
