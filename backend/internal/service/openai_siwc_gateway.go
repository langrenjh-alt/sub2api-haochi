package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/siwc"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const openAISIWCRequestContextKey = "openai_siwc_request"

// MarkOpenAISIWCRequest records the group-level SIWC switch for this request.
// The handler resolves it from the authenticated API key group so the hot
// forwarding path does not need to query the group again.
func MarkOpenAISIWCRequest(c *gin.Context, enabled bool) {
	if c == nil {
		return
	}
	c.Set(openAISIWCRequestContextKey, enabled)
}

// IsOpenAISIWCRequest reports whether this request must use the SIWC upstream.
func IsOpenAISIWCRequest(c *gin.Context) bool {
	if c == nil {
		return false
	}
	value, ok := c.Get(openAISIWCRequestContextKey)
	if !ok {
		return false
	}
	enabled, _ := value.(bool)
	return enabled
}

// openAIGroupSIWCEnabled resolves the group switch for scheduling. The
// authenticated group in context wins; composite routes fall back to the
// scheduler snapshot, mirroring openAIGroupRequiresPrivacySet.
func (s *OpenAIGatewayService) openAIGroupSIWCEnabled(ctx context.Context, groupID *int64) bool {
	if groupID == nil {
		return false
	}
	if ctxGroup, ok := ctx.Value(ctxkey.Group).(*Group); ok && IsGroupContextValid(ctxGroup) && ctxGroup.ID == *groupID {
		return ctxGroup.SIWCEnabled
	}
	if s == nil || s.schedulerSnapshot == nil {
		return false
	}
	group, err := s.schedulerSnapshot.GetGroupByIDLite(ctx, *groupID)
	if err != nil {
		return false
	}
	return group != nil && group.SIWCEnabled
}

// siwcAccessToken returns a valid SIWC bearer token for the account.
func (s *OpenAIGatewayService) siwcAccessToken(ctx context.Context, account *Account) (string, error) {
	if s == nil || s.siwcManager == nil {
		return "", ErrSIWCNotAuthorized
	}
	return s.siwcManager.AccessToken(ctx, account)
}

// buildSIWCUpstreamRequest builds the api.openai.com/v1/responses request used
// by SIWC accounts. It deliberately sends only the standard bearer identity and
// never the ChatGPT Codex headers.
func (s *OpenAIGatewayService) buildSIWCUpstreamRequest(ctx context.Context, account *Account, body []byte, token string) (*http.Request, error) {
	base := strings.TrimRight(strings.TrimSpace(s.siwcManager.Endpoints().APIBase), "/")
	if base == "" {
		base = siwc.DefaultAPIBase
	}
	targetURL := base + "/responses"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req = req.WithContext(WithHTTPUpstreamProfile(req.Context(), HTTPUpstreamProfileOpenAI))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", "sub2api-siwc/1.0")
	return req, nil
}

// IsOpenAIResponsesEndpointPath reports whether the inbound path is the plain
// Responses endpoint (compact and other subpaths excluded).
func IsOpenAIResponsesEndpointPath(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	path := strings.TrimRight(c.Request.URL.Path, "/")
	switch {
	case path == "/responses", path == "/v1/responses", path == "/openai/v1/responses",
		path == "/backend-api/codex/responses":
		return true
	}
	return false
}

// siwcModelFromBody extracts the requested model for diagnostics.
func siwcModelFromBody(body []byte) string {
	return strings.TrimSpace(gjson.GetBytes(body, "model").String())
}

// forwardOpenAISIWC routes an approved SIWC request through the passthrough
// pipeline (which already owns SSE forwarding, usage extraction and failover).
// The Codex-specific transforms are bypassed by the SIWC guards inside the
// passthrough path and its request builder.
func (s *OpenAIGatewayService) forwardOpenAISIWC(ctx context.Context, c *gin.Context, account *Account, body []byte, startTime time.Time) (*OpenAIForwardResult, error) {
	if account == nil || !account.IsOpenAI() || account.Type != AccountTypeOAuth {
		return nil, writeOpenAISIWCError(c, http.StatusBadRequest, "siwc_account_unsupported", "SIWC groups can only route openai oauth (ChatGPT) accounts")
	}
	if !account.HasSIWCAuthorization() {
		return nil, writeOpenAISIWCError(c, http.StatusServiceUnavailable, "siwc_not_authorized", "selected account has no valid SIWC authorization")
	}
	if isOpenAIResponsesCompactPath(c) {
		return nil, writeOpenAISIWCError(c, http.StatusBadRequest, "siwc_route_not_supported", "SIWC only supports POST /v1/responses; /responses/compact is not available")
	}
	sanitized, err := siwc.SanitizeResponsesBody(body)
	if err != nil {
		return nil, writeOpenAISIWCError(c, http.StatusBadRequest, "siwc_invalid_request", err.Error())
	}
	view := newOpenAIRequestView(sanitized)
	SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)
	return s.forwardOpenAIPassthrough(ctx, c, account, sanitized, sanitized, view.Model, false, nil, view.Stream, startTime)
}

// writeOpenAISIWCError writes a non-retryable SIWC error envelope and returns
// the error for the caller.
func writeOpenAISIWCError(c *gin.Context, status int, code, message string) error {
	if c != nil {
		c.JSON(status, gin.H{"error": gin.H{
			"type":    "invalid_request_error",
			"code":    code,
			"message": message,
		}})
	}
	return errors.New(message)
}
