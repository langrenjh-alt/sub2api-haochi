package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/siwc"
)

// SIWC credential keys stored inside accounts.credentials. They are prefixed so
// they never collide with the Codex OAuth fields (access_token/refresh_token)
// and are added to SensitiveCredentialKeys so they never leave the admin API.
const (
	siwcStatusKey            = "siwc_status"
	siwcClientIDKey          = "siwc_client_id"
	siwcHostIDKey            = "siwc_host_id"
	siwcAccessTokenKey       = "siwc_access_token"
	siwcRefreshTokenKey      = "siwc_refresh_token"
	siwcIDTokenKey           = "siwc_id_token"
	siwcTokenTypeKey         = "siwc_token_type"
	siwcScopeKey             = "siwc_scope"
	siwcExpiresAtKey         = "siwc_expires_at"
	siwcEarliestRefreshAtKey = "siwc_earliest_refresh_at"
	siwcSubjectKey           = "siwc_subject"
	siwcEmailKey             = "siwc_email"
	siwcAuthorizedAtKey      = "siwc_authorized_at"
	siwcLastRefreshAtKey     = "siwc_last_refresh_at"
	siwcLastErrorKey         = "siwc_last_error"
)

const (
	SIWCStatusAuthorized      = "authorized"
	SIWCStatusPending         = "pending"
	SIWCStatusReauthRequired  = "reauth_required"
	SIWCStatusScopeMissing    = "scope_missing"
	SIWCStatusUnauthorized    = "unauthorized"
	siwcGroupNotAuthorizedMsg = "no SIWC-authorized account in this group"
)

var (
	ErrSIWCNotAuthorized = infraerrors.New(http.StatusServiceUnavailable, "siwc_not_authorized", "account has no SIWC authorization")
	ErrSIWCReauth        = infraerrors.New(http.StatusUnauthorized, "siwc_reauth_required", "SIWC authorization expired or was revoked; re-authorize the account")
)

// SIWCCredentials is the parsed SIWC credential subset of an account.
type SIWCCredentials struct {
	Status            string
	ClientID          string
	HostID            string
	AccessToken       string
	RefreshToken      string
	IDToken           string
	TokenType         string
	Scope             string
	ExpiresAt         time.Time
	EarliestRefreshAt time.Time
	Subject           string
	Email             string
	AuthorizedAt      time.Time
	LastRefreshAt     time.Time
	LastError         string
}

// HasPlanUsageScope reports whether the granted scope authorizes inference.
func (c SIWCCredentials) HasPlanUsageScope() bool {
	for _, part := range strings.Fields(c.Scope) {
		if part == siwc.ScopeChatGPTDirect {
			return true
		}
	}
	return false
}

func credentialString(credentials map[string]any, key string) string {
	if credentials == nil {
		return ""
	}
	if v, ok := credentials[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func credentialTime(credentials map[string]any, key string) time.Time {
	raw := credentialString(credentials, key)
	if raw == "" {
		return time.Time{}
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts
	}
	return time.Time{}
}

// SIWCCredentialsOf parses the SIWC credential subset.
func SIWCCredentialsOf(account *Account) SIWCCredentials {
	if account == nil {
		return SIWCCredentials{}
	}
	c := account.Credentials
	out := SIWCCredentials{
		Status:            credentialString(c, siwcStatusKey),
		ClientID:          credentialString(c, siwcClientIDKey),
		HostID:            credentialString(c, siwcHostIDKey),
		AccessToken:       credentialString(c, siwcAccessTokenKey),
		RefreshToken:      credentialString(c, siwcRefreshTokenKey),
		IDToken:           credentialString(c, siwcIDTokenKey),
		TokenType:         credentialString(c, siwcTokenTypeKey),
		Scope:             credentialString(c, siwcScopeKey),
		ExpiresAt:         credentialTime(c, siwcExpiresAtKey),
		EarliestRefreshAt: credentialTime(c, siwcEarliestRefreshAtKey),
		Subject:           credentialString(c, siwcSubjectKey),
		Email:             credentialString(c, siwcEmailKey),
		AuthorizedAt:      credentialTime(c, siwcAuthorizedAtKey),
		LastRefreshAt:     credentialTime(c, siwcLastRefreshAtKey),
		LastError:         credentialString(c, siwcLastErrorKey),
	}
	return out
}

// HasSIWCAuthorization reports whether the account can currently serve a SIWC
// request (authorized, refreshable, plan-usage scope granted).
func (a *Account) HasSIWCAuthorization() bool {
	if a == nil || !a.IsOpenAI() || a.Type != AccountTypeOAuth {
		return false
	}
	c := SIWCCredentialsOf(a)
	if c.Status != SIWCStatusAuthorized {
		return false
	}
	if c.ClientID == "" || c.RefreshToken == "" || c.AccessToken == "" {
		return false
	}
	return c.HasPlanUsageScope()
}

// SIWCStatusView is the admin-facing status payload (never includes tokens).
type SIWCStatusView struct {
	Status            string `json:"status"`
	Authorized        bool   `json:"authorized"`
	PlanUsageScope    bool   `json:"plan_usage_scope"`
	ClientID          string `json:"client_id,omitempty"`
	HostID            string `json:"host_id,omitempty"`
	Subject           string `json:"subject,omitempty"`
	Email             string `json:"email,omitempty"`
	Scope             string `json:"scope,omitempty"`
	ExpiresAt         string `json:"expires_at,omitempty"`
	AuthorizedAt      string `json:"authorized_at,omitempty"`
	LastRefreshAt     string `json:"last_refresh_at,omitempty"`
	LastError         string `json:"last_error,omitempty"`
	HasAccessToken    bool   `json:"has_access_token"`
	HasRefreshToken   bool   `json:"has_refresh_token"`
	NeedsReauthorize  bool   `json:"needs_reauthorize"`
	AccountID         int64  `json:"account_id"`
	AccountName       string `json:"account_name,omitempty"`
	AuthorizationHint string `json:"authorization_hint,omitempty"`
}

// SIWCStatusOf builds the admin-facing status view for an account.
func SIWCStatusOf(account *Account) SIWCStatusView {
	view := SIWCStatusView{Status: SIWCStatusUnauthorized}
	if account == nil {
		return view
	}
	c := SIWCCredentialsOf(account)
	if c.Status != "" {
		view.Status = c.Status
	}
	view.AccountID = account.ID
	view.AccountName = account.Name
	view.PlanUsageScope = c.HasPlanUsageScope()
	view.ClientID = c.ClientID
	view.HostID = c.HostID
	view.Subject = c.Subject
	view.Email = c.Email
	view.Scope = c.Scope
	view.HasAccessToken = c.AccessToken != ""
	view.HasRefreshToken = c.RefreshToken != ""
	view.LastError = c.LastError
	if !c.ExpiresAt.IsZero() {
		view.ExpiresAt = c.ExpiresAt.Format(time.RFC3339)
	}
	if !c.AuthorizedAt.IsZero() {
		view.AuthorizedAt = c.AuthorizedAt.Format(time.RFC3339)
	}
	if !c.LastRefreshAt.IsZero() {
		view.LastRefreshAt = c.LastRefreshAt.Format(time.RFC3339)
	}
	view.Authorized = account.HasSIWCAuthorization()
	view.NeedsReauthorize = c.Status == SIWCStatusReauthRequired ||
		(c.Status == SIWCStatusAuthorized && !view.PlanUsageScope)
	if account.Type != AccountTypeOAuth {
		view.AuthorizationHint = "SIWC authorization is only available for openai oauth accounts"
	} else if view.Status == SIWCStatusUnauthorized {
		view.AuthorizationHint = "authorize the account once with Sign in with ChatGPT (Plus/Pro required)"
	}
	return view
}

// SIWCProbeModel is one model entry returned by the SIWC /v1/models catalog.
type SIWCProbeModel struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

// SIWCProbeResult is the admin-facing probe payload.
type SIWCProbeResult struct {
	Status SIWCStatusView  `json:"status"`
	Count  int             `json:"count"`
	Models []SIWCProbeModel `json:"models"`
}

// SIWCAuthSession is one in-flight authorization attempt.
type SIWCAuthSession struct {
	ID          string
	AccountID   int64
	ClientID    string
	HostID      string
	RedirectURI string
	Verifier    string
	State       string
	Nonce       string
	CreatedAt   time.Time
}

// SIWCAuthURLResult is returned to the admin UI.
type SIWCAuthURLResult struct {
	AuthURL     string `json:"auth_url"`
	SessionID   string `json:"session_id"`
	RedirectURI string `json:"redirect_uri"`
	ExpiresAt   string `json:"expires_at"`
	FirstLogin  bool   `json:"first_login"`
}

// siwcRepo / siwcCredentialWriter are the narrow dependencies of the SIWC
// manager. Keeping them separate lets unit tests use a tiny fake while the
// production repository satisfies both.
type siwcRepo interface {
	GetByID(ctx context.Context, id int64) (*Account, error)
}

type siwcCredentialWriter interface {
	UpdateCredentials(ctx context.Context, id int64, credentials map[string]any) error
}

// OpenAISIWCManager owns SIWC authorization, token storage and refresh.
type OpenAISIWCManager struct {
	repo      siwcRepo
	writer    siwcCredentialWriter
	client    *http.Client
	endpoints siwc.Endpoints
	hostID    string

	mu       sync.Mutex
	sessions map[string]*SIWCAuthSession
	locks    map[int64]*sync.Mutex
}

// NewOpenAISIWCManager builds the SIWC manager.
func NewOpenAISIWCManager(repo any) *OpenAISIWCManager {
	m := &OpenAISIWCManager{
		client:    &http.Client{Timeout: 60 * time.Second},
		endpoints: siwcEndpointsFromEnv(),
		hostID:    resolveSIWCHostID(),
		sessions:  map[string]*SIWCAuthSession{},
		locks:     map[int64]*sync.Mutex{},
	}
	if r, ok := repo.(siwcRepo); ok {
		m.repo = r
	}
	if w, ok := repo.(siwcCredentialWriter); ok {
		m.writer = w
	}
	return m
}

// SetHTTPClient overrides the HTTP client (tests).
func (m *OpenAISIWCManager) SetHTTPClient(client *http.Client) {
	if client != nil {
		m.client = client
	}
}

// SetEndpoints overrides the SIWC endpoints (tests).
func (m *OpenAISIWCManager) SetEndpoints(ep siwc.Endpoints) { m.endpoints = ep }

// Endpoints exposes the configured endpoints for tests/diagnostics.
func (m *OpenAISIWCManager) Endpoints() siwc.Endpoints { return m.endpoints }

func siwcEndpointsFromEnv() siwc.Endpoints {
	ep := siwc.DefaultEndpoints()
	override := func(key string, target *string) {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			*target = v
		}
	}
	override("SUB2API_SIWC_AUTHORIZE_URL", &ep.Authorize)
	override("SUB2API_SIWC_TOKEN_URL", &ep.Token)
	override("SUB2API_SIWC_REVOKE_URL", &ep.Revoke)
	override("SUB2API_SIWC_JWKS_URL", &ep.JWKS)
	override("SUB2API_SIWC_ISSUER", &ep.Issuer)
	override("SUB2API_SIWC_RESOURCE", &ep.Resource)
	override("SUB2API_SIWC_API_BASE", &ep.APIBase)
	override("SUB2API_SIWC_REDIRECT_URI", &ep.RedirectURI)
	return ep
}

// resolveSIWCHostID derives a stable opaque host id. The same value is sent for
// every authorization attempt on this host, as required by the SIWC contract.
func resolveSIWCHostID() string {
	if v := strings.TrimSpace(os.Getenv("SUB2API_SIWC_HOST_ID")); v != "" {
		return v
	}
	machineID := ""
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if raw, err := os.ReadFile(path); err == nil {
			machineID = strings.TrimSpace(string(raw))
			if machineID != "" {
				break
			}
		}
	}
	if machineID == "" {
		if host, err := os.Hostname(); err == nil {
			machineID = host
		}
	}
	if machineID == "" {
		if id, err := siwc.NewHostID(); err == nil {
			return id
		}
		return "urn:uuid:00000000-0000-4000-8000-000000000000"
	}
	sum := sha256.Sum256([]byte("sub2api-siwc-host:" + machineID))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return "urn:uuid:" + hex.EncodeToString(b[0:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:16])
}

func (m *OpenAISIWCManager) accountLock(id int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock, ok := m.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		m.locks[id] = lock
	}
	return lock
}

func (m *OpenAISIWCManager) storeSession(session *SIWCAuthSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = map[string]*SIWCAuthSession{}
	}
	now := time.Now()
	for id, s := range m.sessions {
		if now.Sub(s.CreatedAt) > siwc.SessionTTL {
			delete(m.sessions, id)
		}
	}
	m.sessions[session.ID] = session
}

func (m *OpenAISIWCManager) takeSession(id string) *SIWCAuthSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[strings.TrimSpace(id)]
	if s == nil {
		return nil
	}
	if time.Since(s.CreatedAt) > siwc.SessionTTL {
		delete(m.sessions, s.ID)
		return nil
	}
	return s
}

// AuthorizeURL starts a new SIWC authorization attempt for an account.
func (m *OpenAISIWCManager) AuthorizeURL(ctx context.Context, account *Account, agentName string) (*SIWCAuthURLResult, error) {
	if account == nil || account.ID == 0 {
		return nil, errors.New("account is required")
	}
	if account.Platform != PlatformOpenAI || account.Type != AccountTypeOAuth {
		return nil, infraerrors.New(http.StatusBadRequest, "siwc_platform_unsupported", "SIWC authorization requires an openai oauth account")
	}
	creds := SIWCCredentialsOf(account)
	clientID := creds.ClientID
	firstLogin := clientID == ""
	if firstLogin {
		clientID = siwc.DynamicClientID
	}
	state, err := siwc.GenerateState()
	if err != nil {
		return nil, err
	}
	nonce, err := siwc.GenerateNonce()
	if err != nil {
		return nil, err
	}
	verifier, err := siwc.GenerateCodeVerifier()
	if err != nil {
		return nil, err
	}
	sessionID, err := siwc.GenerateSessionID()
	if err != nil {
		return nil, err
	}
	redirect := strings.TrimSpace(m.endpoints.RedirectURI)
	if redirect == "" {
		redirect = siwc.DefaultRedirectURI
	}
	hostID := creds.HostID
	if hostID == "" {
		hostID = m.hostID
	}
	if agentName == "" {
		agentName = siwc.DefaultAgentNameHint
	}
	params := siwc.AuthorizeParams{
		ClientID:      clientID,
		HostID:        hostID,
		RedirectURI:   redirect,
		State:         state,
		Nonce:         nonce,
		CodeChallenge: siwc.CodeChallengeS256(verifier),
	}
	if firstLogin {
		params.AgentNameHint = agentName
	} else {
		params.IDTokenHint = creds.IDToken
		params.LoginHint = creds.Email
	}
	authURL, err := siwc.BuildAuthorizeURL(m.endpoints, params)
	if err != nil {
		return nil, err
	}
	session := &SIWCAuthSession{
		ID:          sessionID,
		AccountID:   account.ID,
		ClientID:    creds.ClientID,
		HostID:      hostID,
		RedirectURI: redirect,
		Verifier:    verifier,
		State:       state,
		Nonce:       nonce,
		CreatedAt:   time.Now(),
	}
	m.storeSession(session)
	return &SIWCAuthURLResult{
		AuthURL:     authURL,
		SessionID:   sessionID,
		RedirectURI: redirect,
		ExpiresAt:   session.CreatedAt.Add(siwc.SessionTTL).Format(time.RFC3339),
		FirstLogin:  firstLogin,
	}, nil
}

// ExchangeCallback completes an authorization attempt from a pasted callback
// URL (or bare query string).
func (m *OpenAISIWCManager) ExchangeCallback(ctx context.Context, account *Account, sessionID, callbackRaw string) (SIWCStatusView, error) {
	if account == nil {
		return SIWCStatusView{}, errors.New("account is required")
	}
	session := m.takeSession(sessionID)
	if session == nil {
		return SIWCStatusView{}, infraerrors.New(http.StatusBadRequest, "siwc_session_not_found", "authorization session not found or expired; start again")
	}
	if session.AccountID != account.ID {
		return SIWCStatusView{}, infraerrors.New(http.StatusBadRequest, "siwc_session_mismatch", "authorization session belongs to another account")
	}
	lock := m.accountLock(account.ID)
	lock.Lock()
	defer lock.Unlock()

	cb, err := siwc.ParseCallback(callbackRaw)
	if err != nil {
		return SIWCStatusView{}, err
	}
	if subtle.ConstantTimeCompare([]byte(cb.State), []byte(session.State)) != 1 {
		return SIWCStatusView{}, infraerrors.New(http.StatusBadRequest, "siwc_state_mismatch", "callback state does not match this authorization attempt")
	}
	if cb.Error != "" {
		return SIWCStatusView{}, &siwc.OAuthError{Status: http.StatusBadRequest, Code: cb.Error, Description: cb.Description}
	}
	issuedClientID := cb.ClientID
	if issuedClientID == "" {
		issuedClientID = session.ClientID
	}
	if issuedClientID == "" || issuedClientID == siwc.DynamicClientID {
		return SIWCStatusView{}, infraerrors.New(http.StatusBadRequest, "siwc_registration_incomplete", "callback did not include the issued client_id; the registration did not complete")
	}
	if session.ClientID != "" && cb.ClientID != "" && cb.ClientID != session.ClientID {
		return SIWCStatusView{}, infraerrors.New(http.StatusConflict, "siwc_client_mismatch", "callback client_id differs from the registered client")
	}
	tokens, err := siwc.ExchangeCode(ctx, m.client, m.endpoints, issuedClientID, cb.Code, session.Verifier, session.RedirectURI, m.endpoints.Resource)
	if err != nil {
		// Preserve the issued client id so the next attempt reuses the
		// registration instead of registering again.
		_ = m.persist(ctx, account, map[string]any{
			siwcClientIDKey: issuedClientID,
			siwcHostIDKey:   session.HostID,
			siwcStatusKey:   SIWCStatusPending,
			siwcLastErrorKey: func() string {
				if err != nil {
					return truncateSIWCError(err.Error())
				}
				return ""
			}(),
		})
		return SIWCStatusView{}, err
	}
	claims, err := siwc.VerifyIDToken(ctx, m.client, m.endpoints, tokens.IDToken, issuedClientID, session.Nonce)
	if err != nil {
		return SIWCStatusView{}, err
	}
	existing := SIWCCredentialsOf(account)
	if existing.Subject != "" && existing.Subject != claims.Subject {
		return SIWCStatusView{}, infraerrors.New(http.StatusConflict, "siwc_account_mismatch", "the authorized ChatGPT account differs from the one already linked")
	}
	scope := tokens.Scope
	status := SIWCStatusAuthorized
	if !scopeHasPlanUsage(scope) {
		status = SIWCStatusScopeMissing
	}
	now := time.Now()
	updates := map[string]any{
		siwcStatusKey:       status,
		siwcClientIDKey:     issuedClientID,
		siwcHostIDKey:       session.HostID,
		siwcAccessTokenKey:  tokens.AccessToken,
		siwcRefreshTokenKey: tokens.RefreshToken,
		siwcIDTokenKey:      tokens.IDToken,
		siwcTokenTypeKey:    tokens.TokenType,
		siwcScopeKey:        scope,
		siwcExpiresAtKey:    tokens.ExpiresAt(now).Format(time.RFC3339),
		siwcSubjectKey:      claims.Subject,
		siwcEmailKey:        claims.Email,
		siwcAuthorizedAtKey: now.Format(time.RFC3339),
		siwcLastErrorKey:    "",
	}
	if earliest, ok := tokens.EarliestRefresh(); ok {
		updates[siwcEarliestRefreshAtKey] = earliest.Format(time.RFC3339)
	}
	if err := m.persist(ctx, account, updates); err != nil {
		return SIWCStatusView{}, err
	}
	if status != SIWCStatusAuthorized {
		return SIWCStatusOf(account), infraerrors.New(http.StatusForbidden, "siwc_scope_missing", "the token does not grant chatgpt.tokens.use.direct; the ChatGPT account may not be eligible for plan usage")
	}
	return SIWCStatusOf(account), nil
}

func scopeHasPlanUsage(scope string) bool {
	for _, part := range strings.Fields(scope) {
		if part == siwc.ScopeChatGPTDirect {
			return true
		}
	}
	return false
}

func truncateSIWCError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}

// persist merges SIWC updates into the account credentials and writes them.
func (m *OpenAISIWCManager) persist(ctx context.Context, account *Account, updates map[string]any) error {
	if account == nil || m.writer == nil {
		return nil
	}
	if account.IsCredentialShadow() {
		return nil
	}
	merged := make(map[string]any, len(account.Credentials)+len(updates))
	for k, v := range account.Credentials {
		merged[k] = v
	}
	for k, v := range updates {
		if k == siwcHostIDKey {
			// host id is per-account metadata; keep it even when the caller
			// does not provide a new value.
			if s, _ := v.(string); s == "" {
				continue
			}
		}
		merged[k] = v
	}
	account.Credentials = merged
	if err := m.writer.UpdateCredentials(ctx, account.ID, merged); err != nil {
		return fmt.Errorf("persist SIWC credentials: %w", err)
	}
	return nil
}

// AccessToken returns a valid SIWC access token, refreshing when needed.
func (m *OpenAISIWCManager) AccessToken(ctx context.Context, account *Account) (string, error) {
	if account == nil || !account.IsOpenAI() || account.Type != AccountTypeOAuth {
		return "", ErrSIWCNotAuthorized
	}
	creds := SIWCCredentialsOf(account)
	if creds.Status == SIWCStatusReauthRequired {
		return "", ErrSIWCReauth
	}
	if creds.ClientID == "" || creds.RefreshToken == "" {
		return "", ErrSIWCNotAuthorized
	}
	if creds.AccessToken != "" && time.Until(creds.ExpiresAt) > siwc.TokenRefreshSkew {
		return creds.AccessToken, nil
	}
	return m.Refresh(ctx, account)
}

// Refresh rotates the SIWC token pair.
func (m *OpenAISIWCManager) Refresh(ctx context.Context, account *Account) (string, error) {
	if account == nil {
		return "", ErrSIWCNotAuthorized
	}
	lock := m.accountLock(account.ID)
	lock.Lock()
	defer lock.Unlock()

	// Re-read the account under the lock: another request may have refreshed
	// while this one waited.
	if m.repo != nil {
		if fresh, err := m.repo.GetByID(ctx, account.ID); err == nil && fresh != nil {
			account = fresh
		}
	}
	creds := SIWCCredentialsOf(account)
	if creds.Status == SIWCStatusReauthRequired {
		return "", ErrSIWCReauth
	}
	if creds.ClientID == "" || creds.RefreshToken == "" {
		return "", ErrSIWCNotAuthorized
	}
	if creds.AccessToken != "" && time.Until(creds.ExpiresAt) > siwc.TokenRefreshSkew {
		return creds.AccessToken, nil
	}
	if !creds.EarliestRefreshAt.IsZero() && time.Now().Before(creds.EarliestRefreshAt) {
		if creds.AccessToken != "" {
			return creds.AccessToken, nil
		}
	}
	tokens, err := siwc.RefreshToken(ctx, m.client, m.endpoints, creds.ClientID, creds.RefreshToken, m.endpoints.Resource)
	if err != nil {
		if siwc.IsInvalidGrant(err) {
			_ = m.persist(ctx, account, map[string]any{
				siwcStatusKey:       SIWCStatusReauthRequired,
				siwcAccessTokenKey:  "",
				siwcRefreshTokenKey: "",
				siwcIDTokenKey:      "",
				siwcLastErrorKey:    truncateSIWCError(err.Error()),
			})
			slog.Warn("siwc.refresh.terminal", "account_id", account.ID, "error", err)
			return "", ErrSIWCReauth
		}
		_ = m.persist(ctx, account, map[string]any{siwcLastErrorKey: truncateSIWCError(err.Error())})
		return "", err
	}
	now := time.Now()
	updates := map[string]any{
		siwcStatusKey:        SIWCStatusAuthorized,
		siwcAccessTokenKey:   tokens.AccessToken,
		siwcRefreshTokenKey:  tokens.RefreshToken,
		siwcTokenTypeKey:     tokens.TokenType,
		siwcExpiresAtKey:     tokens.ExpiresAt(now).Format(time.RFC3339),
		siwcLastRefreshAtKey: now.Format(time.RFC3339),
		siwcLastErrorKey:     "",
	}
	if tokens.Scope != "" {
		updates[siwcScopeKey] = tokens.Scope
	}
	if earliest, ok := tokens.EarliestRefresh(); ok {
		updates[siwcEarliestRefreshAtKey] = earliest.Format(time.RFC3339)
	} else {
		updates[siwcEarliestRefreshAtKey] = ""
	}
	if tokens.IDToken != "" {
		claims, verifyErr := siwc.VerifyIDToken(ctx, m.client, m.endpoints, tokens.IDToken, creds.ClientID, "")
		if verifyErr != nil {
			slog.Warn("siwc.refresh.id_token_verify_failed", "account_id", account.ID, "error", verifyErr)
		} else {
			if creds.Subject != "" && claims.Subject != creds.Subject {
				_ = m.persist(ctx, account, map[string]any{
					siwcStatusKey:       SIWCStatusReauthRequired,
					siwcLastErrorKey:    "refreshed id_token subject mismatch",
				})
				return "", infraerrors.New(http.StatusConflict, "siwc_account_mismatch", "refreshed id_token subject differs from the linked account")
			}
			updates[siwcIDTokenKey] = tokens.IDToken
			if claims.Subject != "" {
				updates[siwcSubjectKey] = claims.Subject
			}
			if claims.Email != "" {
				updates[siwcEmailKey] = claims.Email
			}
		}
	}
	if err := m.persist(ctx, account, updates); err != nil {
		return "", err
	}
	return tokens.AccessToken, nil
}

// Revoke revokes the refresh token remotely and clears local credentials.
func (m *OpenAISIWCManager) Revoke(ctx context.Context, account *Account) (bool, error) {
	if account == nil {
		return false, errors.New("account is required")
	}
	lock := m.accountLock(account.ID)
	lock.Lock()
	defer lock.Unlock()
	creds := SIWCCredentialsOf(account)
	remoteOK := true
	if creds.ClientID != "" && creds.RefreshToken != "" {
		if err := siwc.Revoke(ctx, m.client, m.endpoints, creds.ClientID, creds.RefreshToken); err != nil {
			remoteOK = false
			slog.Warn("siwc.revoke.failed", "account_id", account.ID, "error", err)
		}
	}
	if err := m.persist(ctx, account, map[string]any{
		siwcStatusKey:            SIWCStatusUnauthorized,
		siwcAccessTokenKey:       "",
		siwcRefreshTokenKey:      "",
		siwcIDTokenKey:           "",
		siwcScopeKey:             "",
		siwcExpiresAtKey:         "",
		siwcEarliestRefreshAtKey: "",
		siwcSubjectKey:           "",
		siwcEmailKey:             "",
		siwcAuthorizedAtKey:      "",
		siwcLastRefreshAtKey:     "",
		siwcLastErrorKey:         "",
	}); err != nil {
		return remoteOK, err
	}
	return remoteOK, nil
}

// Probe calls /v1/models with the current SIWC token.
func (m *OpenAISIWCManager) Probe(ctx context.Context, account *Account) ([]siwc.Model, error) {
	token, err := m.AccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	models, err := siwc.ListModels(ctx, m.client, m.endpoints.APIBase, token)
	if err != nil {
		_ = m.persist(ctx, account, map[string]any{siwcLastErrorKey: truncateSIWCError(err.Error())})
		return nil, err
	}
	_ = m.persist(ctx, account, map[string]any{siwcLastErrorKey: ""})
	return models, nil
}
