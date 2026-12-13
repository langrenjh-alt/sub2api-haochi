package service

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const defaultRefundConcurrencyNewRequestPercent = 90

func ValidateRefundConcurrencyPercent(percent int) error {
	if percent < 1 || percent > 100 {
		return infraerrors.BadRequest("INVALID_REFUND_CONCURRENCY_PERCENT", "refund_concurrency_new_request_percent must be an integer between 1 and 100")
	}
	return nil
}

func (g *Group) RefundConcurrencyPercent() int {
	if g == nil || g.RefundConcurrencyNewRequestPercent < 1 || g.RefundConcurrencyNewRequestPercent > 100 {
		return defaultRefundConcurrencyNewRequestPercent
	}
	return g.RefundConcurrencyNewRequestPercent
}

// New requests and sticky hits share the same Redis account-slot set. Lowering
// the acquisition ceiling (not a cached load check) reserves the tail for sticky
// hits atomically, including across gateway processes and groups sharing accounts.
// Integer slots round down; keep one shared slot for very small finite accounts.
// Non-positive concurrency retains the existing unlimited-account semantics.
func (g *Group) RefundNewRequestConcurrency(total int) int {
	if g == nil || !g.RefundConcurrencyEnabled || total <= 0 {
		return total
	}
	percent := g.RefundConcurrencyPercent()
	return max(1, (total/100)*percent+(total%100)*percent/100)
}

type refundConcurrencyGroupKey struct{}
type refundConcurrencyGroupContext struct {
	id    int64
	group *Group
}

func refundConcurrencyGroup(ctx context.Context) *Group {
	policy, _ := ctx.Value(refundConcurrencyGroupKey{}).(refundConcurrencyGroupContext)
	if policy.group != nil && policy.group.RefundConcurrencyEnabled {
		return policy.group
	}
	return nil
}

func (s *OpenAIGatewayService) withRefundConcurrencyGroup(ctx context.Context, groupID *int64) (context.Context, error) {
	id := derefGroupID(groupID)
	if policy, ok := ctx.Value(refundConcurrencyGroupKey{}).(refundConcurrencyGroupContext); ok && policy.id == id {
		return ctx, nil
	}
	var group *Group
	if id > 0 {
		if existing, ok := ctx.Value(ctxkey.Group).(*Group); ok && IsGroupContextValid(existing) && existing.ID == id {
			group = existing
		} else if s.schedulerSnapshot != nil {
			var err error
			group, err = s.schedulerSnapshot.GetGroupByIDLite(ctx, id)
			if err != nil {
				// As with the other optional group policies, a missing snapshot
				// must not change legacy selection when there is no known policy.
				// Authenticated requests normally carry the hydrated group above.
				slog.Warn("refund_concurrency_group_load_failed", "group_id", id, "error", err)
				group = nil
			}
		}
	}
	if group != nil && group.RefundConcurrencyEnabled && s.concurrencyService == nil {
		return ctx, fmt.Errorf("%w: refund concurrency requires account slot service", ErrNoAvailableAccounts)
	}
	return context.WithValue(ctx, refundConcurrencyGroupKey{}, refundConcurrencyGroupContext{id: id, group: group}), nil
}

func refundOrderedAccounts(accounts []*Account) []*Account {
	ordered := append([]*Account(nil), accounts...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	return ordered
}

// Called only after existing sticky lookup/eligibility/wait logic has run.
// A session hash without a binding is a NEW request, not a sticky hit.
func (s *GatewayService) selectRefundNewRequest(ctx context.Context, group *Group, groupID *int64, sessionHash string, candidates []*Account) (*AccountSelectionResult, error) {
	ordered := refundOrderedAccounts(candidates)
	for _, account := range ordered {
		result, err := s.tryAcquireAccountSlot(ctx, account.ID, group.RefundNewRequestConcurrency(account.Concurrency))
		if err != nil {
			return nil, err
		}
		if !result.Acquired {
			continue
		}
		if !s.checkAndRegisterSession(ctx, account, sessionHash) {
			result.ReleaseFunc()
			continue
		}
		selection, err := s.newSelectionResult(ctx, groupID, account, true, result.ReleaseFunc, nil)
		if err != nil {
			return nil, err
		}
		if sessionHash != "" && s.cache != nil {
			_ = s.bindGatewayStickySessionDuringSelection(ctx, groupID, sessionHash, account.ID)
		}
		return selection, nil
	}
	// Only queue after trying EVERY eligible account; the waiter must use the
	// same reduced ceiling, otherwise queued new requests could steal the reserve.
	cfg := s.schedulingConfig()
	for _, account := range ordered {
		if !s.checkAndRegisterSession(ctx, account, sessionHash) {
			continue
		}
		return s.newSelectionResult(ctx, groupID, account, false, nil, &AccountWaitPlan{
			AccountID: account.ID, MaxConcurrency: group.RefundNewRequestConcurrency(account.Concurrency),
			Timeout: cfg.FallbackWaitTimeout, MaxWaiting: cfg.FallbackMaxWaiting,
		})
	}
	return nil, ErrNoAvailableAccounts
}

func (s *OpenAIGatewayService) selectRefundNewRequest(ctx context.Context, groupID *int64, platform, sessionHash, requestedModel string, requireCompact bool, capability OpenAIEndpointCapability, preserveBinding bool, candidates []*Account) (*AccountSelectionResult, error) {
	group := refundConcurrencyGroup(ctx)
	ordered := refundOrderedAccounts(candidates)
	var waitAccount *Account
	for _, candidate := range ordered {
		fresh := s.recheckSelectedOpenAIAccountFromDB(ctx, candidate, groupID, platform, requestedModel, requireCompact, capability)
		if fresh == nil {
			continue
		}
		result, err := s.tryAcquireAccountSlot(ctx, fresh.ID, group.RefundNewRequestConcurrency(fresh.Concurrency))
		if err != nil {
			return nil, err
		}
		if result == nil || !result.Acquired {
			if waitAccount == nil {
				waitAccount = fresh
			}
			continue
		}
		selection, err := s.newAcquiredSelectionResult(ctx, groupID, fresh, result.ReleaseFunc)
		if err != nil {
			return nil, err
		}
		if sessionHash != "" && !preserveBinding {
			_ = s.bindOpenAIStickySessionDuringSelection(ctx, groupID, sessionHash, fresh.ID)
		}
		return selection, nil
	}
	if waitAccount != nil {
		cfg := s.schedulingConfig()
		return s.newSelectionResult(ctx, groupID, waitAccount, false, nil, &AccountWaitPlan{
			AccountID: waitAccount.ID, MaxConcurrency: group.RefundNewRequestConcurrency(waitAccount.Concurrency),
			Timeout: cfg.FallbackWaitTimeout, MaxWaiting: cfg.FallbackMaxWaiting,
		})
	}
	return nil, noAvailableOpenAISelectionError(requestedModel, requireCompact, "refund_concurrency_candidates_exhausted")
}

func refundOpenAIConcurrency(ctx context.Context, req OpenAIAccountScheduleRequest, account *Account) int {
	if req.StickyWeighted && ((req.StickyAccountID > 0 && req.StickyAccountID == account.ID) ||
		(req.StickyPreviousAccountID > 0 && req.StickyPreviousAccountID == account.ID)) {
		return account.Concurrency
	}
	return refundConcurrencyGroup(ctx).RefundNewRequestConcurrency(account.Concurrency)
}

func (s *defaultOpenAIAccountScheduler) selectRefundOrdered(ctx context.Context, req OpenAIAccountScheduleRequest, filtered []*Account, stats openAISelectionFilterStats) (*AccountSelectionResult, int, int, float64, error) {
	ordered := refundOrderedAccounts(filtered)
	selectionOrder := make([]openAIAccountCandidateScore, 0, len(ordered))
	for _, account := range ordered {
		selectionOrder = append(selectionOrder, openAIAccountCandidateScore{account: account})
	}
	// Do not truncate to Top-K, prefer subscription pools, or trust cached load.
	// Each candidate must be tried in ID order using the atomic slot operation.
	budget := newOpenAISelectionProbeBudget()
	result, compactBlocked, err := s.tryAcquireOpenAISelectionOrderWithBudget(ctx, req, selectionOrder, budget)
	if err != nil || result != nil {
		return result, len(ordered), len(ordered), 0, err
	}
	return s.finishLoadBalanceSelectionFallback(ctx, req, openAIAccountLoadSelectionAttempt{
		selectionOrder: selectionOrder, candidateCount: len(ordered), topK: len(ordered), compactBlocked: compactBlocked,
	}, budget, stats)
}
