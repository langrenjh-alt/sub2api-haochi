//go:build unit

package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const wrappedOAuthOverload = `{"error":{"code":null,"message":"authentication failed (status=503): {\"error\":\"Too many concurrent requests\"}","param":null,"type":"authentication_error"}}`

func TestEastWrappedOAuthOverload(t *testing.T) {
	for _, tt := range []struct {
		name     string
		body     string
		overload bool
		revoked  bool
	}{
		{"production_shape", wrappedOAuthOverload, true, false},
		{"real_401", `{"error":{"type":"authentication_error","message":"Invalid access token"}}`, false, false},
		{"revoked_with_misleading_message", `{"error":{"type":"authentication_error","code":"token_revoked","message":"authentication failed (status=503): {\"error\":\"Too many concurrent requests\"}"}}`, false, true},
		{"echoed_wrapper", `{"error":{"type":"authentication_error","message":"Invalid access token"},"input":{"message":"authentication failed (status=503): {\"error\":\"Too many concurrent requests\"}"}}`, false, false},
		{"different_503", `{"error":{"type":"authentication_error","message":"authentication failed (status=503): {\"error\":\"unknown failure\"}"}}`, false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(tt.body)
			headers := http.Header{"Retry-After": {"2"}}
			for _, entry := range []string{"gateway", "rate_limiter"} {
				t.Run(entry, func(t *testing.T) {
					repo := &rateLimitAccountRepoStub{}
					invalidator := &tokenCacheInvalidatorRecorder{}
					cfg := &config.Config{}
					limits := NewRateLimitService(repo, nil, cfg, nil, nil)
					limits.SetTokenCacheInvalidator(invalidator)
					gateway := &OpenAIGatewayService{rateLimitService: limits}
					limits.SetAccountRuntimeBlocker(gateway)
					account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth,
						Credentials: map[string]any{"refresh_token": "fixture"}}
					var blocked bool
					if entry == "gateway" {
						blocked = gateway.handleOpenAIAccountUpstreamError(context.Background(), account, http.StatusUnauthorized, headers, body, "gpt-6.2-astra")
					} else {
						blocked = limits.HandleUpstreamError(context.Background(), account, http.StatusUnauthorized, headers, body, "gpt-6.2-astra")
					}
					if tt.overload {
						t.Logf("blocked=%v temp=%d permanent=%d invalidations=%d", blocked, repo.tempCalls, repo.setErrorCalls, len(invalidator.accounts))
						require.False(t, blocked)
						require.Zero(t, repo.tempCalls)
						require.Zero(t, repo.setErrorCalls)
						require.Empty(t, invalidator.accounts)
						require.False(t, gateway.isOpenAIAccountRuntimeBlocked(account))
						require.True(t, shouldFailoverOpenAIPassthroughResponse(account, http.StatusUnauthorized, body))
						failover := gateway.newOpenAIAccountFailoverError(account, http.StatusUnauthorized, headers, body, extractUpstreamErrorMessage(body), blocked, false)
						require.Equal(t, http.StatusServiceUnavailable, failover.StatusCode)
						require.Equal(t, http.StatusServiceUnavailable, failover.ClientStatusCode)
						require.Equal(t, "Upstream service is temporarily overloaded, please retry later", failover.ClientMessage)
						require.True(t, failover.IsOpenAICapacityShed())
						require.True(t, failover.RetryableOnSameAccount)
						require.Equal(t, 2*time.Second, failover.SameAccountRetryDelay)
					} else {
						require.True(t, blocked)
						if tt.revoked {
							require.Equal(t, 1, repo.setErrorCalls)
						} else {
							require.Equal(t, 1, repo.tempCalls)
							require.Len(t, invalidator.accounts, 1)
						}
					}
				})
			}
		})
	}
}

func TestEastWrappedOAuthOverload_ResponsesForward(t *testing.T) {
	for _, mode := range []string{"standard", "passthrough"} {
		t.Run(mode, func(t *testing.T) {
			body := []byte(`{"model":"gpt-6.2-astra","stream":false,"instructions":"fixture","input":"fixture"}`)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
			c.Request.Header.Set("Content-Type", "application/json")
			upstream := &httpUpstreamRecorder{responses: []*http.Response{
				{StatusCode: http.StatusUnauthorized, Header: http.Header{"Content-Type": {"application/json"}, "Retry-After": {"1"}}, Body: io.NopCloser(strings.NewReader(wrappedOAuthOverload))},
				{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"resp_fixture","status":"completed","model":"gpt-6.2-astra","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`))},
			}}
			repo := &rateLimitAccountRepoStub{}
			invalidator := &tokenCacheInvalidatorRecorder{}
			cfg := &config.Config{}
			limits := NewRateLimitService(repo, nil, cfg, nil, nil)
			limits.SetTokenCacheInvalidator(invalidator)
			gateway := &OpenAIGatewayService{httpUpstream: upstream, rateLimitService: limits}
			limits.SetAccountRuntimeBlocker(gateway)
			first := openAIFailoverCachedBodyTestAccount(1, "first", nil)
			first.Credentials["refresh_token"] = "fixture"
			if mode == "passthrough" {
				first.Extra = map[string]any{"openai_passthrough": true}
			}
			next := openAIFailoverCachedBodyTestAccount(2, "next", nil)
			_, err := gateway.Forward(context.Background(), c, first, body)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, http.StatusServiceUnavailable, failover.StatusCode)
			require.False(t, c.Writer.Written())
			require.Zero(t, repo.tempCalls)
			require.Empty(t, invalidator.accounts)
			result, err := gateway.Forward(context.Background(), c, next, body)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, upstream.bodies, 2)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), "resp_fixture")
		})
	}
}
