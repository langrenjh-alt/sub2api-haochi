// Package siwc implements the OpenAI "Sign in with ChatGPT" (SIWC) OAuth and
// inference wire protocol used by sub2api's group-level siwc route.
//
// The package is deliberately standalone: it does not reuse the Codex OAuth
// client in internal/pkg/openai because SIWC uses a different client
// (dynamic registration), a different authorization endpoint, a different
// scope set and a different inference host (api.openai.com instead of
// chatgpt.com/backend-api).
package siwc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	// DynamicClientID is the sentinel client id used only for the first
	// dynamic registration attempt. It must never be persisted as the
	// account's client id and must never be used to exchange or refresh a
	// token.
	DynamicClientID = "dynamic_agent_client"

	// Scopes required for ChatGPT plan usage. Order is not significant to the
	// server but kept stable so URLs are reproducible in diagnostics.
	Scopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"

	// ScopeChatGPTDirect is the scope that authorizes plan usage. A token set
	// without it can complete login but must not be used for inference.
	ScopeChatGPTDirect = "chatgpt.tokens.use.direct"

	// DefaultRedirectURI is the loopback callback required for the local /
	// open-source dynamic-registration flow. Host must be 127.0.0.1, never
	// localhost; only the port may change between attempts.
	DefaultRedirectURI = "http://127.0.0.1:1455/auth/callback"

	// DefaultResource / DefaultAPIBase select the Responses API audience.
	DefaultResource = "https://api.openai.com/v1"
	DefaultAPIBase  = "https://api.openai.com/v1"

	// DefaultAgentNameHint is shown to the user on the consent screen.
	DefaultAgentNameHint = "sub2api"

	// SessionTTL bounds an authorization attempt.
	SessionTTL = 30 * time.Minute

	// TokenRefreshSkew refreshes an access token shortly before expiry.
	TokenRefreshSkew = 2 * time.Minute
)

// Endpoints groups the SIWC HTTP endpoints so tests can point them at a mock
// server. Production always uses DefaultEndpoints.
type Endpoints struct {
	Authorize   string
	Token       string
	Revoke      string
	JWKS        string
	Issuer      string
	Resource    string
	APIBase     string
	RedirectURI string
}

// DefaultEndpoints returns the production SIWC endpoints.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Authorize:   "https://auth.openai.com/api/accounts/authorize",
		Token:       "https://auth.openai.com/api/accounts/oauth/token",
		Revoke:      "https://auth.openai.com/api/accounts/oauth/revoke",
		JWKS:        "https://auth.openai.com/.well-known/jwks.json",
		Issuer:      "https://auth.openai.com",
		Resource:    DefaultResource,
		APIBase:     DefaultAPIBase,
		RedirectURI: DefaultRedirectURI,
	}
}

// OAuthError is a structured OAuth error returned by the SIWC token or
// authorization endpoint.
type OAuthError struct {
	Status      int
	Code        string
	Description string
	RequestID   string
}

func (e *OAuthError) Error() string {
	if e == nil {
		return ""
	}
	msg := strings.TrimSpace(e.Code)
	if msg == "" {
		msg = fmt.Sprintf("http_%d", e.Status)
	}
	if desc := strings.TrimSpace(e.Description); desc != "" {
		msg += ": " + desc
	}
	if rid := strings.TrimSpace(e.RequestID); rid != "" {
		msg += " (request_id " + rid + ")"
	}
	return "siwc oauth: " + msg
}

// IsInvalidGrant reports whether the error is a terminal invalid_grant.
func IsInvalidGrant(err error) bool {
	var oe *OAuthError
	if errors.As(err, &oe) {
		switch strings.TrimSpace(oe.Code) {
		case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired",
			"refresh_token_invalidated", "refresh_token_reused":
			return true
		}
	}
	return false
}

// IsInvalidScope reports whether the authorization request was rejected
// because the client may not request the SIWC scope (e.g. a Codex client).
func IsInvalidScope(err error) bool {
	var oe *OAuthError
	return errors.As(err, &oe) && strings.TrimSpace(oe.Code) == "invalid_scope"
}

// AuthorizeParams carries one authorization attempt.
type AuthorizeParams struct {
	ClientID      string
	AgentNameHint string
	HostID        string
	RedirectURI   string
	Scope         string
	Resource      string
	State         string
	Nonce         string
	CodeChallenge string
	IDTokenHint   string
	LoginHint     string
	Prompt        string
}

// BuildAuthorizeURL renders the SIWC authorization URL.
func BuildAuthorizeURL(ep Endpoints, p AuthorizeParams) (string, error) {
	if strings.TrimSpace(p.ClientID) == "" {
		return "", errors.New("siwc: client_id is required")
	}
	if strings.TrimSpace(p.State) == "" || strings.TrimSpace(p.Nonce) == "" {
		return "", errors.New("siwc: state and nonce are required")
	}
	if strings.TrimSpace(p.CodeChallenge) == "" {
		return "", errors.New("siwc: code_challenge is required")
	}
	redirect := strings.TrimSpace(p.RedirectURI)
	if redirect == "" {
		redirect = ep.RedirectURI
		if redirect == "" {
			redirect = DefaultRedirectURI
		}
	}
	if err := ValidateRedirectURI(redirect); err != nil {
		return "", err
	}
	scope := strings.TrimSpace(p.Scope)
	if scope == "" {
		scope = Scopes
	}
	resource := strings.TrimSpace(p.Resource)
	if resource == "" {
		resource = ep.Resource
		if resource == "" {
			resource = DefaultResource
		}
	}
	q := url.Values{}
	q.Set("client_id", strings.TrimSpace(p.ClientID))
	if name := strings.TrimSpace(p.AgentNameHint); name != "" {
		q.Set("agent_name_hint", name)
	}
	if host := strings.TrimSpace(p.HostID); host != "" {
		q.Set("ext_agent_host_id", host)
	}
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirect)
	q.Set("scope", scope)
	q.Set("resource", resource)
	q.Set("state", strings.TrimSpace(p.State))
	q.Set("nonce", strings.TrimSpace(p.Nonce))
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", strings.TrimSpace(p.CodeChallenge))
	if v := strings.TrimSpace(p.IDTokenHint); v != "" {
		q.Set("id_token_hint", v)
	}
	if v := strings.TrimSpace(p.LoginHint); v != "" {
		q.Set("login_hint", v)
	}
	if v := strings.TrimSpace(p.Prompt); v != "" {
		q.Set("prompt", v)
	}
	return ep.Authorize + "?" + q.Encode(), nil
}

// ValidateRedirectURI enforces the loopback rules: http scheme, 127.0.0.1
// host and the /auth/callback path.
func ValidateRedirectURI(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("siwc: invalid redirect_uri: %w", err)
	}
	if u.Scheme != "http" {
		return errors.New("siwc: redirect_uri must use http")
	}
	if u.Hostname() != "127.0.0.1" {
		return errors.New("siwc: redirect_uri host must be 127.0.0.1")
	}
	if u.Path != "/auth/callback" {
		return errors.New("siwc: redirect_uri path must be /auth/callback")
	}
	if _, err := strconv.Atoi(u.Port()); err != nil {
		return errors.New("siwc: redirect_uri must include an explicit port")
	}
	return nil
}

// Callback is the parsed authorization callback.
type Callback struct {
	Code        string
	State       string
	ClientID    string
	Scope       string
	Error       string
	Description string
}

// ParseCallback accepts either a full callback URL or a bare query string.
func ParseCallback(raw string) (*Callback, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("siwc: empty callback")
	}
	if !strings.Contains(raw, "?") {
		raw = "http://127.0.0.1/auth/callback?" + strings.TrimPrefix(raw, "?")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("siwc: parse callback: %w", err)
	}
	q := u.Query()
	cb := &Callback{
		Code:        strings.TrimSpace(q.Get("code")),
		State:       strings.TrimSpace(q.Get("state")),
		ClientID:    strings.TrimSpace(q.Get("client_id")),
		Scope:       strings.TrimSpace(q.Get("scope")),
		Error:       strings.TrimSpace(q.Get("error")),
		Description: strings.TrimSpace(q.Get("error_description")),
	}
	if cb.Code == "" && cb.Error == "" {
		return nil, errors.New("siwc: callback has neither code nor error")
	}
	return cb, nil
}

// TokenResponse is the SIWC token endpoint response.
type TokenResponse struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	IDToken           string `json:"id_token"`
	TokenType         string `json:"token_type"`
	ExpiresIn         int64  `json:"expires_in"`
	Scope             string `json:"scope"`
	EarliestRefreshAt any    `json:"earliest_refresh_at"`
}

// ExpiresAt converts expires_in into an absolute time.
func (t *TokenResponse) ExpiresAt(now time.Time) time.Time {
	exp := t.ExpiresIn
	if exp <= 0 {
		exp = 3600
	}
	return now.Add(time.Duration(exp) * time.Second)
}

// EarliestRefresh parses the optional earliest_refresh_at value.
func (t *TokenResponse) EarliestRefresh() (time.Time, bool) {
	switch v := t.EarliestRefreshAt.(type) {
	case float64:
		return unixAuto(v), true
	case json.Number:
		f, err := v.Float64()
		if err == nil {
			return unixAuto(f), true
		}
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return time.Time{}, false
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return unixAuto(f), true
		}
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

func unixAuto(v float64) time.Time {
	// Heuristic: values past 1e12 are milliseconds.
	if v > 1e12 {
		return time.UnixMilli(int64(v))
	}
	return time.Unix(int64(v), 0)
}

// GenerateState returns a URL-safe random state value.
func GenerateState() (string, error) { return randomToken(32) }

// GenerateNonce returns a URL-safe random OIDC nonce.
func GenerateNonce() (string, error) { return randomToken(32) }

// GenerateSessionID returns a random session identifier.
func GenerateSessionID() (string, error) { return randomToken(24) }

// GenerateCodeVerifier returns an RFC 7636 code verifier (base64url, 64 bytes).
func GenerateCodeVerifier() (string, error) { return randomToken(64) }

// CodeChallengeS256 derives the S256 challenge for a verifier.
func CodeChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewHostID returns a stable opaque host identifier in the documented
// urn:uuid:<UUIDv4> form.
func NewHostID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return "urn:uuid:" + fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func tokenRequest(ctx context.Context, hc *http.Client, tokenURL string, form url.Values) (*TokenResponse, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sub2api-siwc/1.0")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	requestID := firstNonEmpty(resp.Header.Get("x-oai-request-id"), resp.Header.Get("openai-request-id"), resp.Header.Get("x-request-id"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseOAuthError(resp.StatusCode, body, requestID)
	}
	var out TokenResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("siwc: decode token response: %w", err)
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return nil, errors.New("siwc: token response missing access_token")
	}
	if out.TokenType == "" {
		out.TokenType = "Bearer"
	}
	return &out, nil
}

func parseOAuthError(status int, body []byte, requestID string) error {
	oe := &OAuthError{Status: status, RequestID: requestID}
	var envelope struct {
		Error       any    `json:"error"`
		Code        string `json:"code"`
		Message     string `json:"message"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &envelope)
	switch v := envelope.Error.(type) {
	case string:
		oe.Code = strings.TrimSpace(v)
	case map[string]any:
		if c, ok := v["code"].(string); ok {
			oe.Code = strings.TrimSpace(c)
		}
		if d, ok := v["message"].(string); ok {
			oe.Description = strings.TrimSpace(d)
		}
		if d, ok := v["error_description"].(string); ok && oe.Description == "" {
			oe.Description = strings.TrimSpace(d)
		}
		if oe.Code == "" {
			if t, ok := v["type"].(string); ok {
				oe.Code = strings.TrimSpace(t)
			}
		}
	}
	if oe.Code == "" {
		oe.Code = strings.TrimSpace(envelope.Code)
	}
	if oe.Description == "" {
		oe.Description = strings.TrimSpace(firstNonEmpty(envelope.Description, envelope.Message))
	}
	if oe.Code == "" {
		oe.Code = strings.TrimSpace(gjson.GetBytes(body, "detail.code").String())
	}
	if oe.Description == "" {
		oe.Description = strings.TrimSpace(gjson.GetBytes(body, "detail").String())
	}
	return oe
}

// ExchangeCode redeems an authorization code for a SIWC token set.
func ExchangeCode(ctx context.Context, hc *http.Client, ep Endpoints, clientID, code, verifier, redirectURI, resource string) (*TokenResponse, error) {
	if strings.TrimSpace(clientID) == "" || clientID == DynamicClientID {
		return nil, errors.New("siwc: exchange requires the issued client_id")
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", clientID)
	form.Set("code", code)
	form.Set("code_verifier", verifier)
	if redirectURI == "" {
		redirectURI = ep.RedirectURI
	}
	form.Set("redirect_uri", redirectURI)
	if resource == "" {
		resource = ep.Resource
	}
	form.Set("resource", resource)
	return tokenRequest(ctx, hc, ep.Token, form)
}

// RefreshToken rotates a SIWC access/refresh token pair.
func RefreshToken(ctx context.Context, hc *http.Client, ep Endpoints, clientID, refreshToken, resource string) (*TokenResponse, error) {
	if strings.TrimSpace(clientID) == "" || clientID == DynamicClientID {
		return nil, errors.New("siwc: refresh requires the issued client_id")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refreshToken)
	if resource == "" {
		resource = ep.Resource
	}
	form.Set("resource", resource)
	return tokenRequest(ctx, hc, ep.Token, form)
}

// Revoke requests refresh-token revocation. An empty 200 is success.
func Revoke(ctx context.Context, hc *http.Client, ep Endpoints, clientID, refreshToken string) error {
	if hc == nil {
		hc = http.DefaultClient
	}
	form := url.Values{}
	form.Set("token", refreshToken)
	form.Set("token_type_hint", "refresh_token")
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.Revoke, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseOAuthError(resp.StatusCode, body, resp.Header.Get("x-request-id"))
	}
	return nil
}

// Model is one entry of the SIWC model catalog.
type Model struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

// ListModels fetches the SIWC model catalog (shape: {"models":[...]}).
func ListModels(ctx context.Context, hc *http.Client, apiBase, accessToken string) ([]Model, error) {
	if hc == nil {
		hc = http.DefaultClient
	}
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = DefaultAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sub2api-siwc/1.0")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseAPIError(resp.StatusCode, body, resp.Header)
	}
	var out struct {
		Models []Model `json:"models"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("siwc: decode models: %w", err)
	}
	return out.Models, nil
}

// APIError is a non-OAuth Responses/models API error.
type APIError struct {
	Status    int
	Code      string
	Message   string
	Param     string
	RequestID string
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	msg := fmt.Sprintf("siwc api: http %d", e.Status)
	if e.Code != "" {
		msg += " " + e.Code
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

func parseAPIError(status int, body []byte, header http.Header) error {
	requestID := firstNonEmpty(header.Get("x-oai-request-id"), header.Get("openai-request-id"), header.Get("x-request-id"))
	return &APIError{
		Status:    status,
		Code:      strings.TrimSpace(firstNonEmpty(gjson.GetBytes(body, "error.code").String(), gjson.GetBytes(body, "detail.code").String(), gjson.GetBytes(body, "code").String())),
		Message:   strings.TrimSpace(firstNonEmpty(gjson.GetBytes(body, "error.message").String(), gjson.GetBytes(body, "detail.message").String(), gjson.GetBytes(body, "message").String(), gjson.GetBytes(body, "detail").String())),
		Param:     strings.TrimSpace(gjson.GetBytes(body, "error.param").String()),
		RequestID: requestID,
	}
}

// siwcForbiddenFields lists the fields the SIWC Responses route rejects.
// max_output_tokens is intentionally included: the live route currently
// accepts it, but the documented contract forbids it.
var siwcForbiddenFields = []string{
	"background",
	"conversation",
	"max_output_tokens",
	"max_tool_calls",
	"metadata",
	"moderation",
	"multi_agent",
	"prompt",
	"prompt_cache_retention",
	"safety_identifier",
	"temperature",
	"top_logprobs",
	"top_p",
	"truncation",
	"user",
}

// SanitizeResponsesBody rewrites an inbound Responses body into the SIWC
// subset: store=false, stream=true, no previous_response_id and none of the
// documented forbidden fields.
func SanitizeResponsesBody(body []byte) ([]byte, error) {
	if len(bytes.TrimSpace(body)) == 0 || !gjson.ValidBytes(body) {
		return body, errors.New("siwc: invalid responses body")
	}
	out := body
	changed := false
	if v := gjson.GetBytes(out, "previous_response_id"); v.Exists() {
		next, err := sjson.DeleteBytes(out, "previous_response_id")
		if err != nil {
			return body, err
		}
		out, changed = next, true
	}
	for _, field := range siwcForbiddenFields {
		if !gjson.GetBytes(out, field).Exists() {
			continue
		}
		next, err := sjson.DeleteBytes(out, field)
		if err != nil {
			return body, err
		}
		out, changed = next, true
	}
	if v := gjson.GetBytes(out, "store"); !v.Exists() || v.Type != gjson.False {
		next, err := sjson.SetBytes(out, "store", false)
		if err != nil {
			return body, err
		}
		out, changed = next, true
	}
	if v := gjson.GetBytes(out, "stream"); !v.Exists() || v.Type != gjson.True {
		next, err := sjson.SetBytes(out, "stream", true)
		if err != nil {
			return body, err
		}
		out, changed = next, true
	}
	if changed {
		return out, nil
	}
	return body, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
