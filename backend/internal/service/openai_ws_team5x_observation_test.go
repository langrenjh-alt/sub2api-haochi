package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type team5xFakeTransport struct {
	HTTPUpstream
	status  int
	err     error
	calls   int
	smartWS bool
}

func (f *team5xFakeTransport) Do(*http.Request, string, int64, int) (*http.Response, error) {
	f.calls++
	if f.smartWS {
		header := make(http.Header)
		header.Set("X-Sub2-Upstream-Transport", "websocket")
		return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader("event: response.created\n\n"))}, nil
	}
	return &http.Response{StatusCode: f.status, Body: http.NoBody}, f.err
}

func TestTeam5xTransportOnlyObservesBusinessResponses(t *testing.T) {
	upstream := &team5xFakeTransport{status: 429}
	g := &team5xGuard{batch: make(map[team5xBinding]map[string]Team5xSample)}
	s := &OpenAIGatewayService{httpUpstream: upstream, team5xGuard: g}
	a := &Account{ID: 42, Type: AccountTypeOAuth, Platform: PlatformOpenAI, Schedulable: true}
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{ID: 2, Name: "Team5x", Platform: PlatformOpenAI})
	ctx = context.WithValue(ctx, ctxkey.Group429RequestID, "server-id")
	request := func(path string) *http.Request {
		return httptest.NewRequestWithContext(ctx, http.MethodPost, path, nil)
	}
	for _, path := range []string{"/v1/responses/input_tokens", "/v1/messages/count_tokens/"} {
		_, err := s.doOpenAIUpstream(request(path), "", a)
		require.NoError(t, err)
	}
	upstream.err = errors.New("local transport failure")
	_, err := s.doOpenAIUpstream(request("/v1/responses"), "", a)
	require.ErrorIs(t, err, upstream.err)
	require.Empty(t, g.batch)

	upstream.err, upstream.smartWS = nil, true
	resp, err := s.doOpenAIUpstream(request("/v1/responses"), "", a)
	require.NoError(t, err)
	require.Empty(t, g.batch)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 1, g.size)
	upstream.smartWS = false
	ctx = context.WithValue(ctx, ctxkey.Group429RequestID, "http-id")

	upstream.err, upstream.status = nil, http.StatusOK
	_, err = s.doOpenAIUpstream(request("/v1/responses"), "", a)
	require.NoError(t, err)
	key := team5xBinding{id: a.ID, epoch: Group429Epoch(a)}
	require.Positive(t, g.batch[key]["http-id"].SeenMS)
	require.Zero(t, g.batch[key]["http-id"].FailureMS)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = request("/v1/responses")
	s.handleOpenAIStreamTerminalAccountSideEffects(c, a, []byte(`{"type":"response.failed","response":{"error":{"status":429}}}`), "", nil)
	require.Positive(t, g.batch[key]["http-id"].FailureMS)
	upstream.status = http.StatusTooManyRequests
	_, err = s.doOpenAIUpstream(request("/v1/responses"), "", a)
	require.NoError(t, err)
	require.Equal(t, 2, g.size)

	// A real handshake 429 has a turn-scoped ID. A local timeout is not a response.
	relayCtx := team5xRelayTurnContext(ctx, 1)
	s.handleOpenAIWSDialTransientFailure(relayCtx, a, "", context.DeadlineExceeded)
	require.Equal(t, 2, g.size)
	s.handleOpenAIWSDialTransientFailure(relayCtx, a, "", &openAIWSDialError{StatusCode: 429})
	require.Positive(t, g.batch[key]["http-id:1"].FailureMS)

	enabled := false
	a.ManualSchedulable = &enabled
	before := upstream.calls
	_, err = s.doOpenAIUpstream(request("/v1/responses"), "", a)
	require.ErrorIs(t, err, errTeam5xDispatchBlocked)
	require.Equal(t, before, upstream.calls)
	_, err = s.forwardOpenAIWSV2(ctx, c, a, nil, "", "", "", OpenAIWSProtocolDecision{}, false, false, "", "", time.Now(), 1, "", nil)
	require.ErrorIs(t, err, errTeam5xDispatchBlocked)
	require.Equal(t, 3, g.size)
}

func TestTeam5xWSObservesEachTurnAndUpgradesLater429(t *testing.T) {
	var frames team5xWSObservation
	require.Zero(t, frames.nextStatus(1, "session.created", nil))
	require.Equal(t, 200, frames.nextStatus(1, "response.created", nil))
	require.Zero(t, frames.nextStatus(1, "response.output_text.delta", nil))
	require.Zero(t, frames.nextStatus(1, "response.completed", nil))
	require.Equal(t, 200, frames.nextStatus(2, "response.created", nil))
	require.Equal(t, 429, frames.nextStatus(2, "error", []byte(`{"error":{"code":"rate_limit_exceeded"}}`)))
	require.Zero(t, frames.nextStatus(2, "response.failed", []byte(`{"response":{"error":{"status_code":429}}}`)))
	require.Zero(t, frames.nextStatus(2, "response.created", nil))
	require.Zero(t, frames.nextStatus(3, "error", []byte(`{"error":{"message":"rate limit exceeded"}}`)))
	require.Zero(t, frames.nextStatus(3, "error", []byte(`{"error":{"type":"rate_limit_error","status":400}}`)))
	require.Zero(t, frames.nextStatus(3, "error", []byte(`{"error":{"type":"rate_limit_error","code":"cyber_policy"}}`)))
	require.Zero(t, frames.nextStatus(3, "error", []byte(`{"status":429`)))
	require.Equal(t, 503, frames.nextStatus(3, "error", []byte(`{"status":503}`)))
	require.Equal(t, 429, frames.nextStatus(4, "response.failed", []byte(`{"response":{"error":{"type":"rate_limit_error"}}}`)))

	ctx := context.WithValue(context.Background(), ctxkey.Group429RequestID, "server-id")
	require.Equal(t, "server-id:1", team5xRelayTurnContext(ctx, 1).Value(ctxkey.Group429RequestID))
	require.Equal(t, "server-id:2", team5xRelayTurnContext(ctx, 2).Value(ctxkey.Group429RequestID))
	require.Equal(t, "server-id", ctx.Value(ctxkey.Group429RequestID))
	require.Nil(t, team5xRelayTurnContext(context.Background(), 2).Value(ctxkey.Group429RequestID))
}
