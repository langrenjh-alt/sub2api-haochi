package handler

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

const (
	openAI429RecoveryKey        = "openai429Recovery"
	openAI429RecoveryWindow     = 30 * time.Second
	openAI429RecoveryMaxRetries = 10
)

// The budget belongs to one downstream request (one turn for WS). Account
// health resets and account switches cannot renew it. The deadline bounds
// scheduling and retry starts, never an already running successful generation.
type openAI429Recovery struct {
	mu                sync.Mutex
	configuredLimit   *int
	deadline          time.Time
	responsesDeadline time.Time
	retries           int
	limit             int
	lastErr           *service.UpstreamFailoverError
}

func openAI429RecoveryFor(c *gin.Context) *openAI429Recovery {
	if value, ok := c.Get(openAI429RecoveryKey); ok {
		budget, valid := value.(*openAI429Recovery)
		if !valid {
			panic("invalid OpenAI 429 recovery context")
		}
		return budget
	}
	budget := &openAI429Recovery{}
	c.Set(openAI429RecoveryKey, budget)
	return budget
}

func (b *openAI429Recovery) allow(account *service.Account, err *service.UpstreamFailoverError, sameAccountCount, retryLimit int, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.deadline.IsZero() {
		if account == nil || !account.IsOpenAIOAuthLike() || err == nil || err.StatusCode != http.StatusTooManyRequests {
			return true
		}
		b.deadline = now.Add(openAI429RecoveryWindow)
		maxRetries := openAI429RecoveryMaxRetries
		if b.configuredLimit != nil {
			maxRetries = *b.configuredLimit
		}
		b.limit = min(maxRetries, retryLimit)
	}
	b.lastErr = err
	if retryLimit <= 0 || b.retries >= b.limit || !now.Before(b.deadline) {
		return false
	}
	// Freeze the earliest deadline; a fresh account-level error may shorten it
	// but must never extend the downstream request's recovery window.
	if !err.SameAccountRetryDeadline.IsZero() && err.SameAccountRetryDeadline.Before(b.deadline) {
		b.deadline = err.SameAccountRetryDeadline
	}
	if !now.Before(b.deadline) {
		return false
	}
	err.SameAccountRetryDeadline = b.deadline
	if sameAccountRetryAllowed(err, sameAccountCount, retryLimit) {
		if !now.Add(sameAccountRetryDelayFor(err, sameAccountCount+1)).Before(b.deadline) {
			return false
		}
	}
	b.retries++
	return true
}

func (b *openAI429Recovery) expired(now time.Time) *service.UpstreamFailoverError {
	b.mu.Lock()
	defer b.mu.Unlock()
	if deadline := b.effectiveDeadlineLocked(); !deadline.IsZero() && !now.Before(deadline) {
		return b.lastErr
	}
	return nil
}

func (b *openAI429Recovery) selectionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	b.mu.Lock()
	deadline := b.effectiveDeadlineLocked()
	b.mu.Unlock()
	if deadline.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, deadline)
}

func (b *openAI429Recovery) waitTimeout(timeout time.Duration, now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	deadline := b.effectiveDeadlineLocked()
	if deadline.IsZero() {
		return timeout
	}
	// A nonpositive timeout means "use default" to the concurrency helper.
	// Keep an expired budget positive so it cannot become a fresh long wait.
	remaining := max(time.Nanosecond, deadline.Sub(now))
	if timeout <= 0 || remaining < timeout {
		return remaining
	}
	return timeout
}

func (b *openAI429Recovery) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deadline = time.Time{}
	b.responsesDeadline = time.Time{}
	b.configuredLimit = nil
	b.retries, b.limit, b.lastErr = 0, 0, nil
}

func (h *OpenAIGatewayHandler) endExpiredOpenAI429Recovery(c *gin.Context, streamStarted bool) bool {
	if err := openAI429RecoveryFor(c).expired(time.Now()); err != nil {
		if !failoverClientGone(c) {
			requestLogger(c, "handler.openai_gateway").Warn("openai.recovery_deadline_exhausted", zap.Int("upstream_status", err.StatusCode))
			h.handleFailoverExhausted(c, err, streamStarted)
		}
		return true
	}
	return false
}

func (h *OpenAIGatewayHandler) allowOpenAI429Recovery(c *gin.Context, account *service.Account, err *service.UpstreamFailoverError, sameAccountCount int) bool {
	budget := openAI429RecoveryFor(c)
	budget.mu.Lock()
	if budget.configuredLimit == nil && account != nil && account.IsOpenAIOAuthLike() && err != nil && err.StatusCode == http.StatusTooManyRequests {
		limit := h.gatewayService.OpenAI429MaxRetries(c.Request.Context())
		budget.configuredLimit = &limit
	}
	budget.mu.Unlock()
	retryLimit := openAI429SameAccountRetryLimit(c, err, account)
	if budget.allow(account, err, sameAccountCount, retryLimit, time.Now()) {
		return true
	}
	requestLogger(c, "handler.openai_gateway").Warn("openai.429_recovery_exhausted",
		zap.Int64("account_id", account.ID), zap.Int("max_retries", retryLimit),
		zap.Duration("recovery_window", openAI429RecoveryWindow))
	return false
}

// Use the same frozen policy for the request budget and the actual retry loop.
func openAI429SameAccountRetryLimit(c *gin.Context, err *service.UpstreamFailoverError, account *service.Account) int {
	limit := effectiveSameAccountRetryLimit(err, account)
	if account == nil || !account.IsOpenAIOAuthLike() || err == nil || err.StatusCode != http.StatusTooManyRequests {
		return limit
	}
	b := openAI429RecoveryFor(c)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.configuredLimit == nil {
		return limit
	}
	configured := *b.configuredLimit
	if account.IsPoolMode() {
		configured = min(configured, limit)
	}
	if err.SameAccountRetryMax > 0 {
		configured = min(configured, err.SameAccountRetryMax)
	}
	return configured
}

// HTTP Responses only. The window starts at the first upstream 429/503,
// not when the client connects. It includes backoff, account selection and
// slot queues, but is never attached to a running generation. A 503 alone
// never starts the independent OAuth 429 counter or resets an existing one.
func (h *OpenAIGatewayHandler) allowOpenAIResponsesRetry(c *gin.Context, account *service.Account, err *service.UpstreamFailoverError, count int) bool {
	if !h.allowOpenAI429Recovery(c, account, err, count) {
		return false
	}
	if h.cfg == nil || h.cfg.Gateway.OpenAIResponsesRetryWindowSeconds <= 0 {
		return true
	}
	window := time.Duration(h.cfg.Gateway.OpenAIResponsesRetryWindowSeconds) * time.Second
	limit := openAI429SameAccountRetryLimit(c, err, account)
	b := openAI429RecoveryFor(c)
	parent, _ := c.Request.Context().Deadline()
	if b.allowResponses(account, err, count, limit, time.Now(), parent, window) {
		return true
	}
	requestLogger(c, "handler.openai_gateway").Warn("openai.responses_retry_window_exhausted",
		zap.Int("upstream_status", err.StatusCode), zap.Duration("window", window), zap.Duration("retry_delay", err.SameAccountRetryDelay))
	return false
}

func (b *openAI429Recovery) allowResponses(account *service.Account, err *service.UpstreamFailoverError, count, limit int, now, parent time.Time, window time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.responsesDeadline.IsZero() {
		if window <= 0 || account == nil || !account.IsOpenAI() || err == nil || (err.StatusCode != http.StatusTooManyRequests && err.StatusCode != http.StatusServiceUnavailable) {
			return true
		}
		b.responsesDeadline = now.Add(window)
		if !parent.IsZero() && parent.Before(b.responsesDeadline) {
			b.responsesDeadline = parent
		}
	}
	b.lastErr = err
	deadline := b.effectiveDeadlineLocked()
	if !now.Before(deadline) {
		return false
	}
	if !sameAccountRetryAllowed(err, count, limit) {
		return true
	}
	if d := err.SameAccountRetryDeadline; !d.IsZero() && d.Before(deadline) {
		deadline = d
	}
	// Don't truncate an upstream minimum to squeeze in another attempt.
	if err.StatusCode == http.StatusTooManyRequests || err.StatusCode == http.StatusServiceUnavailable {
		if minimum := err.OpenAIRetryAfterMinimum(); minimum > sameAccountRetryDelayFor(err, count+1) {
			err.SameAccountRetryDelay = minimum
		}
	}
	return now.Add(sameAccountRetryDelayFor(err, count+1)).Before(deadline)
}

func (b *openAI429Recovery) effectiveDeadlineLocked() time.Time {
	if b.deadline.IsZero() || (!b.responsesDeadline.IsZero() && b.responsesDeadline.Before(b.deadline)) {
		return b.responsesDeadline
	}
	return b.deadline
}
