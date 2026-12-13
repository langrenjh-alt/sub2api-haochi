package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/siwc"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

type siwcFakeRepo struct {
	mu      sync.Mutex
	account *Account
	writes  int
}

func (r *siwcFakeRepo) GetByID(_ context.Context, id int64) (*Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.account == nil || r.account.ID != id {
		return nil, fmt.Errorf("not found")
	}
	clone := *r.account
	clone.Credentials = map[string]any{}
	for k, v := range r.account.Credentials {
		clone.Credentials[k] = v
	}
	return &clone, nil
}

func (r *siwcFakeRepo) UpdateCredentials(_ context.Context, id int64, credentials map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.account == nil || r.account.ID != id {
		return fmt.Errorf("not found")
	}
	r.account.Credentials = map[string]any{}
	for k, v := range credentials {
		r.account.Credentials[k] = v
	}
	r.writes++
	return nil
}

func (r *siwcFakeRepo) current() *Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	clone := *r.account
	clone.Credentials = map[string]any{}
	for k, v := range r.account.Credentials {
		clone.Credentials[k] = v
	}
	return &clone
}

type siwcMockServer struct {
	t        *testing.T
	server   *httptest.Server
	key      *rsa.PrivateKey
	nonce    string
	clientID string
	access   string
	refresh  string
	revoked  bool
}

func newSIWCMockServer(t *testing.T) *siwcMockServer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	m := &siwcMockServer{t: t, key: key, clientID: "oaiapp_testclient", access: "at_1", refresh: "rt_1"}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", m.handleToken)
	mux.HandleFunc("/jwks", m.handleJWKS)
	mux.HandleFunc("/models", m.handleModels)
	mux.HandleFunc("/revoke", m.handleRevoke)
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *siwcMockServer) endpoints() siwc.Endpoints {
	ep := siwc.DefaultEndpoints()
	ep.Token = m.server.URL + "/token"
	ep.JWKS = m.server.URL + "/jwks"
	ep.Revoke = m.server.URL + "/revoke"
	ep.APIBase = m.server.URL
	ep.RedirectURI = siwc.DefaultRedirectURI
	ep.Issuer = "https://auth.openai.com"
	return ep
}

func (m *siwcMockServer) idToken(nonce string) string {
	claims := jwt.MapClaims{
		"iss":   "https://auth.openai.com",
		"aud":   m.clientID,
		"sub":   "chatgpt-user-1",
		"email": "plus@example.test",
		"iat":   time.Now().Unix(),
		"exp":   time.Now().Add(time.Hour).Unix(),
	}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "siwc-test"
	signed, err := token.SignedString(m.key)
	if err != nil {
		m.t.Fatalf("sign id_token: %v", err)
	}
	return signed
}

func (m *siwcMockServer) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		if r.Form.Get("code") != "good-code" || r.Form.Get("client_id") != m.clientID {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": m.access,
			"refresh_token": m.refresh,
			"id_token":     m.idToken(m.nonce),
			"token_type":   "Bearer",
			"expires_in":   3600,
			"scope":        siwc.Scopes,
		})
	case "refresh_token":
		if r.Form.Get("refresh_token") != m.refresh || r.Form.Get("client_id") != m.clientID {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		m.access = "at_2"
		m.refresh = "rt_2"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": m.access,
			"refresh_token": m.refresh,
			"id_token":     m.idToken(""),
			"token_type":   "Bearer",
			"expires_in":   3600,
			"scope":        siwc.Scopes,
		})
	default:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"unsupported_grant_type"}`))
	}
}

func (m *siwcMockServer) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	pub := m.key.PublicKey
	n := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"keys": []map[string]any{{"kty": "RSA", "kid": "siwc-test", "alg": "RS256", "n": n, "e": e}},
	})
}

func (m *siwcMockServer) handleModels(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.1","display_name":"GPT-5.1","visibility":"list"},{"slug":"gpt-5.2","display_name":"GPT-5.2","visibility":"list"}]}`))
}

func (m *siwcMockServer) handleRevoke(w http.ResponseWriter, _ *http.Request) {
	m.revoked = true
	w.WriteHeader(http.StatusOK)
}

func TestSIWCAuthorizeExchangeRefreshProbeRevoke(t *testing.T) {
	mock := newSIWCMockServer(t)
	repo := &siwcFakeRepo{account: &Account{
		ID:          42,
		Name:        "chatgpt-plus",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{},
	}}
	mgr := NewOpenAISIWCManager(repo)
	mgr.SetEndpoints(mock.endpoints())
	mgr.SetHTTPClient(mock.server.Client())

	ctx := context.Background()
	auth, err := mgr.AuthorizeURL(ctx, repo.current(), "sub2api")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(auth.AuthURL)
	if err != nil {
		t.Fatalf("parse auth url: %v", err)
	}
	if got := parsed.Query().Get("client_id"); got != siwc.DynamicClientID {
		t.Fatalf("first login client_id = %q", got)
	}
	if got := parsed.Query().Get("agent_name_hint"); got != "sub2api" {
		t.Fatalf("agent_name_hint = %q", got)
	}
	mock.nonce = parsed.Query().Get("nonce")
	state := parsed.Query().Get("state")

	status, err := mgr.ExchangeCallback(ctx, repo.current(), auth.SessionID,
		"http://127.0.0.1:1455/auth/callback?code=good-code&state="+url.QueryEscape(state)+"&client_id="+mock.clientID)
	if err != nil {
		t.Fatalf("ExchangeCallback: %v", err)
	}
	if !status.Authorized || status.Email != "plus@example.test" {
		t.Fatalf("unexpected status: %+v", status)
	}
	current := repo.current()
	if !current.HasSIWCAuthorization() {
		t.Fatalf("account should be authorized, credentials=%v", current.Credentials)
	}
	if current.GetCredential("siwc_access_token") != "at_1" {
		t.Fatalf("access token not stored: %v", current.GetCredential("siwc_access_token"))
	}

	// Force expiry and refresh.
	repo.mu.Lock()
	repo.account.Credentials["siwc_expires_at"] = time.Now().Add(-time.Minute).Format(time.RFC3339)
	repo.mu.Unlock()
	current = repo.current()
	token, err := mgr.AccessToken(ctx, current)
	if err != nil {
		t.Fatalf("AccessToken refresh: %v", err)
	}
	if token != "at_2" {
		t.Fatalf("refreshed token = %q", token)
	}
	if got := repo.current().GetCredential("siwc_refresh_token"); got != "rt_2" {
		t.Fatalf("rotated refresh token = %v", got)
	}

	models, err := mgr.Probe(ctx, repo.current())
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("models = %d", len(models))
	}

	remote, err := mgr.Revoke(ctx, repo.current())
	if err != nil || !remote || !mock.revoked {
		t.Fatalf("Revoke remote=%v err=%v revoked=%v", remote, err, mock.revoked)
	}
	if repo.current().HasSIWCAuthorization() {
		t.Fatal("account should be unauthorized after revoke")
	}
}

func TestSIWCExchangeRejectsStateMismatch(t *testing.T) {
	mock := newSIWCMockServer(t)
	repo := &siwcFakeRepo{account: &Account{ID: 7, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{}}}
	mgr := NewOpenAISIWCManager(repo)
	mgr.SetEndpoints(mock.endpoints())
	mgr.SetHTTPClient(mock.server.Client())

	auth, err := mgr.AuthorizeURL(context.Background(), repo.current(), "sub2api")
	if err != nil {
		t.Fatalf("AuthorizeURL: %v", err)
	}
	_, err = mgr.ExchangeCallback(context.Background(), repo.current(), auth.SessionID,
		"http://127.0.0.1:1455/auth/callback?code=good-code&state=wrong&client_id="+mock.clientID)
	if err == nil {
		t.Fatal("expected state mismatch error")
	}
}

func TestSIWCUpstreamRequestShape(t *testing.T) {
	mock := newSIWCMockServer(t)
	repo := &siwcFakeRepo{account: &Account{ID: 9, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{}}}
	mgr := NewOpenAISIWCManager(repo)
	ep := mock.endpoints()
	ep.APIBase = "https://api.openai.test/v1"
	mgr.SetEndpoints(ep)
	svc := &OpenAIGatewayService{siwcManager: mgr}
	req, err := svc.buildSIWCUpstreamRequest(context.Background(), repo.current(), []byte(`{"model":"gpt-5.1","stream":true}`), "at-token")
	if err != nil {
		t.Fatalf("buildSIWCUpstreamRequest: %v", err)
	}
	if got := req.URL.String(); got != "https://api.openai.test/v1/responses" {
		t.Fatalf("url = %q", got)
	}
	if got := req.Header.Get("Authorization"); got != "Bearer at-token" {
		t.Fatalf("authorization = %q", got)
	}
	for _, forbidden := range []string{"originator", "version", "session_id", "conversation_id", "chatgpt-account-id"} {
		if got := req.Header.Get(forbidden); got != "" {
			t.Fatalf("codex header %s leaked: %q", forbidden, got)
		}
	}
	if got := req.Header.Get("Accept"); got != "text/event-stream" {
		t.Fatalf("accept = %q", got)
	}
}

func TestSIWCRoutePathGuard(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/v1/responses", true},
		{"/responses/", true},
		{"/backend-api/codex/responses", true},
		{"/v1/responses/compact", false},
		{"/v1/chat/completions", false},
		{"/v1/images/generations", false},
	}
	for _, tc := range cases {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
		if got := IsOpenAIResponsesEndpointPath(c); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.path, got, tc.want)
		}
	}
}

func TestSIWCCredentialsReadiness(t *testing.T) {
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{
		"siwc_status":        SIWCStatusAuthorized,
		"siwc_client_id":     "oaiapp_x",
		"siwc_access_token":  "at",
		"siwc_refresh_token": "rt",
		"siwc_scope":         "openid " + siwc.ScopeChatGPTDirect,
	}}
	if !account.HasSIWCAuthorization() {
		t.Fatal("expected ready account")
	}
	account.Credentials["siwc_scope"] = "openid profile email"
	if account.HasSIWCAuthorization() {
		t.Fatal("account without plan usage scope must not be ready")
	}
	account.Credentials["siwc_scope"] = "openid " + siwc.ScopeChatGPTDirect
	account.Credentials["siwc_status"] = SIWCStatusReauthRequired
	if account.HasSIWCAuthorization() {
		t.Fatal("reauth-required account must not be ready")
	}
}
