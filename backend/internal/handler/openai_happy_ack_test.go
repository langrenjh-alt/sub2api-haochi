//go:build unit

package handler

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const happyAckRequest = `{"model":"gpt-5.4","input":"hello","stream":true}`

func happyAckHandlerSettings(t *testing.T, early bool, delayMS int) *service.SettingService {
	t.Helper()
	ctx := context.Background()
	repo := &contentModerationHandlerSettingRepo{values: map[string]string{
		service.SettingKeyRateLimit429CooldownSettings: `{"openai_oauth_max_retries":0}`,
	}}
	settings := service.NewSettingService(repo, &config.Config{})
	defaults, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	// UpdateSettings refreshes the process-wide forwarding cache. Enable just
	// the test API key's group and restore defaults when the test is done.
	enabled := *defaults
	enabled.HappyFirstTokenSettings = service.HappyFirstTokenSettings{
		EarlyAck: early,
		GroupOverrides: []service.HappyFirstTokenGroupOverride{
			{GroupID: 9101, Enabled: true, MinDelayMS: delayMS, MaxDelayMS: delayMS},
		},
	}
	require.NoError(t, settings.UpdateSettings(ctx, &enabled))
	t.Cleanup(func() { require.NoError(t, settings.UpdateSettings(ctx, defaults)) })
	return settings
}

func happyAckOAuthAccounts(count int, passthrough bool) []service.Account {
	accounts := preContentAccounts(count)
	for i := range accounts {
		accounts[i].Name = "openai-oauth"
		accounts[i].Type = service.AccountTypeOAuth
		accounts[i].Credentials = map[string]any{"access_token": "test-token"}
		accounts[i].Extra = map[string]any{"openai_passthrough": passthrough}
	}
	return accounts
}

func TestHappyAckResponsesFailover(t *testing.T) {
	// A zero delay in connected mode makes the gateway emit immediately upon
	// receiving SSE headers. None of the fake upstreams sends an ACK.
	settings := happyAckHandlerSettings(t, false, 0)
	const ack = "event: gateway.status\n" + `data: {"type":"gateway.status","metadata":{"gateway_status":"upstream_connected"}}` + "\n\n"
	const usage = `data: {"type":"response.in_progress","response":{"usage":{"input_tokens":5}}}` + "\n\n"
	const args = `data: {"type":"response.function_call_arguments.delta","delta":"{}"}` + "\n\n"
	const text = `data: {"type":"response.output_text.delta","delta":"first"}` + "\n\n"
	failed := strings.Replace(preContentHandlerCreated, "resp_pc", "resp_discarded", 1) + preContentHandlerFailed
	for _, mode := range []string{"ordinary", "passthrough"} {
		for _, tc := range []struct {
			name       string
			first      string
			secondHTTP int
			calls      int
			success    bool
		}{
			{"retry and succeed", failed, 0, 2, true},
			{"retry exhausted", failed, http.StatusServiceUnavailable, 2, false},
			{"HTTP rejection on retry", failed, http.StatusBadRequest, 2, false},
			{"already metered", usage + preContentHandlerFailed, 0, 1, false},
			{"tool interrupted", args, 0, 1, false},
			{"text interrupted", text, 0, 1, false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				rec, upstream := servePreContentScenario(t, "/v1/responses", preContentFailoverScenario{
					accounts:    happyAckOAuthAccounts(2, mode == "passthrough"),
					settings:    settings,
					requestBody: happyAckRequest,
					respond: func(call int) (*http.Response, error) {
						if call == 1 {
							return preContentSSEResponse(io.NopCloser(strings.NewReader(tc.first))), nil
						}
						if tc.secondHTTP != 0 {
							return &http.Response{
								StatusCode: tc.secondHTTP,
								Header:     http.Header{"Content-Type": []string{"application/json"}},
								Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","message":"upstream rejected request"}}`)),
							}, nil
						}
						return preContentSSEResponse(io.NopCloser(strings.NewReader(preContentHandlerSuccess))), nil
					},
				})
				got := rec.Body.String()
				require.Equal(t, tc.calls, upstream.calls(), got)
				if tc.calls == 2 {
					require.NotEqual(t, upstream.hits[0], upstream.hits[1], got)
				}
				require.Equal(t, http.StatusOK, rec.Code, got)
				require.Contains(t, rec.Result().Header.Get("Content-Type"), "text/event-stream")
				require.True(t, strings.HasPrefix(got, ack), got)
				require.Equal(t, 1, strings.Count(got, "event: gateway.status"), got)
				require.NotContains(t, got, "resp_discarded")
				require.NotContains(t, got, "\n{")
				if tc.success {
					require.Equal(t, 1, strings.Count(got, `"type":"response.created"`), got)
					require.Equal(t, 1, strings.Count(got, `"type":"response.output_text.delta"`), got)
					require.Contains(t, got, "answer from second account")
					require.Equal(t, 1, strings.Count(got, `"type":"response.completed"`), got)
					require.NotContains(t, got, "response.failed")
				} else {
					require.Equal(t, 1, strings.Count(got, `"type":"response.failed"`), got)
					require.NotContains(t, got, "response.completed")
					require.NotContains(t, got, "answer from second account")
					if tc.first == args || tc.first == text {
						require.Equal(t, 1, strings.Count(got, tc.first), got)
					}
				}
			})
		}
	}
}

func TestHappyAckResponsesBeforeAckPreserves429(t *testing.T) {
	settings := happyAckHandlerSettings(t, true, 500)
	for _, mode := range []string{"ordinary", "passthrough"} {
		t.Run(mode, func(t *testing.T) {
			rec, upstream := servePreContentScenario(t, "/v1/responses", preContentFailoverScenario{
				accounts:    happyAckOAuthAccounts(1, mode == "passthrough"),
				settings:    settings,
				requestBody: happyAckRequest,
				respond: func(int) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusTooManyRequests,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"rate_limit_error","message":"rate limited"}}`)),
					}, nil
				},
			})
			got := rec.Body.String()
			require.Equal(t, 1, upstream.calls(), got)
			require.Equal(t, http.StatusTooManyRequests, rec.Code, got)
			require.Contains(t, rec.Result().Header.Get("Content-Type"), "application/json")
			require.True(t, gjson.Valid(got), got)
			require.Equal(t, "rate_limit_error", gjson.Get(got, "error.type").String(), got)
			require.NotContains(t, got, "gateway.status")
		})
	}
}
