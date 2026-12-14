package handler

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestEastResponsesRetryBudget(t *testing.T) {
	now := time.Now()
	account := &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}
	makeErr := func(status int) *service.UpstreamFailoverError {
		return &service.UpstreamFailoverError{StatusCode: status, RetryableOnSameAccount: true, RequestScopedTransient: true}
	}
	var b openAI429Recovery
	allow := func(err *service.UpstreamFailoverError, elapsed time.Duration) bool {
		return b.allowResponses(account, err, 0, 3, now.Add(elapsed), time.Time{}, 10*time.Second)
	}
	require.True(t, allow(makeErr(400), 0))
	require.True(t, b.responsesDeadline.IsZero())
	require.True(t, b.allowResponses(account, makeErr(503), 0, 3, now, time.Time{}, 0))
	require.True(t, b.responsesDeadline.IsZero())

	first := makeErr(503)
	require.True(t, allow(first, 0))
	require.Zero(t, b.retries)
	require.True(t, b.deadline.IsZero())
	require.Equal(t, 3*time.Second, b.waitTimeout(0, now.Add(7*time.Second)))
	require.Equal(t, time.Millisecond, b.waitTimeout(time.Millisecond, now))
	second := makeErr(429)
	require.True(t, b.allow(account, second, 0, 3, now.Add(9*time.Second)))
	require.True(t, allow(second, 9*time.Second))
	require.Equal(t, 1, b.retries)
	ctx, cancel := b.selectionContext(context.Background())
	defer cancel()
	deadline, ok := ctx.Deadline()
	require.True(t, ok)
	require.Equal(t, now.Add(10*time.Second), deadline)
	last := makeErr(503)
	require.False(t, allow(last, 9500*time.Millisecond)) // delay ends exactly at deadline
	require.Same(t, last, b.expired(deadline))
	require.Equal(t, time.Nanosecond, b.waitTimeout(0, deadline))
	b.reset()
	require.Nil(t, b.expired(deadline))
	require.Zero(t, b.waitTimeout(0, deadline))
	require.True(t, b.allowResponses(account, first, 0, 3, now, now.Add(2*time.Second), 10*time.Second))
	require.Equal(t, 2*time.Second, b.waitTimeout(0, now))
}

func TestEastResponsesRetryHonorsUpstream(t *testing.T) {
	account := &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}
	now := time.Now()
	for _, tt := range []struct {
		header  string
		delay   time.Duration
		allowed bool
	}{
		{"100", 0, true}, // keep the longer built-in backoff
		{"1750", 1750 * time.Millisecond, true},
		{"25000", 25 * time.Second, false},
	} {
		var b openAI429Recovery
		e := &service.UpstreamFailoverError{StatusCode: 503, RetryableOnSameAccount: true, ResponseHeaders: http.Header{"Retry-After-Ms": []string{tt.header}}}
		require.Equal(t, tt.allowed, b.allowResponses(account, e, 0, 2, now, time.Time{}, 10*time.Second))
		require.Equal(t, tt.delay, e.SameAccountRetryDelay)
	}
	var b openAI429Recovery
	e := &service.UpstreamFailoverError{StatusCode: 429, RetryableOnSameAccount: true, SameAccountRetryDeadline: now.Add(3 * time.Second)}
	require.True(t, b.allow(account, e, 0, 2, now))
	require.True(t, b.allowResponses(account, e, 0, 2, now, time.Time{}, 10*time.Second))
	require.Equal(t, 3*time.Second, b.waitTimeout(0, now))
	require.False(t, b.allowResponses(account, e, 0, 2, now.Add(3*time.Second), time.Time{}, 10*time.Second))
}
