package service

import (
	"bytes"
	"context"
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/smartws"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type smartWSSettingsStub struct {
	mu     sync.Mutex
	values map[string]string
	fail   bool
}

func (r *smartWSSettingsStub) Get(ctx context.Context, key string) (*Setting, error) {
	value, err := r.GetValue(ctx, key)
	if err != nil {
		return nil, err
	}
	return &Setting{Key: key, Value: value}, nil
}

func (r *smartWSSettingsStub) GetValue(_ context.Context, k string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return "", errors.New("fixture unavailable")
	}
	v, ok := r.values[k]
	if !ok {
		return "", ErrSettingNotFound
	}
	return v, nil
}
func (r *smartWSSettingsStub) Set(_ context.Context, k, v string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.values[k] = v
	return nil
}
func (r *smartWSSettingsStub) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return nil, nil
}
func (r *smartWSSettingsStub) SetMultiple(_ context.Context, _ map[string]string) error { return nil }
func (r *smartWSSettingsStub) GetAll(_ context.Context) (map[string]string, error)      { return nil, nil }
func (r *smartWSSettingsStub) Delete(_ context.Context, _ string) error                 { return nil }
func (r *smartWSSettingsStub) CompareAndSwapGroupSmartWS(_ context.Context, _ int64, k string, previous *string, next string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.values[k]
	if (previous == nil && ok) || (previous != nil && (!ok || old != *previous)) {
		return false, nil
	}
	r.values[k] = next
	return true, nil
}

type smartWSGroupStub struct{}

func (smartWSGroupStub) GetByID(_ context.Context, id int64) (*Group, error) {
	platform := PlatformOpenAI
	if id == 2 {
		platform = PlatformAnthropic
	}
	return &Group{ID: id, Platform: platform, Status: "active", Hydrated: true}, nil
}
func fixtureSmartWSSettings() (*SettingService, *smartWSSettingsStub) {
	r := &smartWSSettingsStub{values: map[string]string{}}
	return &SettingService{settingRepo: r, defaultSubGroupReader: smartWSGroupStub{}}, r
}
func TestSmartWSGroupPolicyCASAndDefaultOff(t *testing.T) {
	s, _ := fixtureSmartWSSettings()
	ctx := context.Background()
	p, e := s.GetGroupSmartWS(ctx, 1)
	if e != nil || p.Enabled || p.Revision != 0 || s.GroupSmartWSEnabled(ctx, 1) {
		t.Fatalf("absent must be off: %v %v", p, e)
	}
	p, e = s.UpdateGroupSmartWS(ctx, 1, true, 0)
	if e != nil || !p.Enabled || p.Revision != 1 || !s.GroupSmartWSEnabled(ctx, 1) {
		t.Fatalf("enable: %v %v", p, e)
	}
	if _, e = s.UpdateGroupSmartWS(ctx, 1, false, 0); !errors.Is(e, ErrGroupSmartWSConflict) {
		t.Fatalf("stale revision accepted: %v", e)
	}
	p, e = s.UpdateGroupSmartWS(ctx, 1, false, 1)
	if e != nil || p.Enabled || s.GroupSmartWSEnabled(ctx, 1) {
		t.Fatalf("disable: %v %v", p, e)
	}
	if _, e = s.UpdateGroupSmartWS(ctx, 2, true, 0); !errors.Is(e, ErrGroupSmartWSUnsupported) {
		t.Fatalf("non-OpenAI enabled: %v", e)
	}
}
func TestSmartWSGroupPolicyExpiredFailureDoesNotReuseEnabled(t *testing.T) {
	s, r := fixtureSmartWSSettings()
	s.groupSmartWSCache = map[int64]groupSmartWSCacheEntry{1: {enabled: true, expires: time.Now().Add(-time.Second)}}
	r.fail = true
	if s.GroupSmartWSEnabled(context.Background(), 1) {
		t.Fatal("expired enabled setting survived read failure")
	}
}

type smartWSPoolStub struct {
	calls        int
	proxy, scope string
}

func (p *smartWSPoolStub) Try(_ *http.Request, proxy, scope string) (*http.Response, bool, error) {
	p.calls++
	p.proxy = proxy
	p.scope = scope
	return &http.Response{StatusCode: 200, Header: http.Header{"X-Sub2-Upstream-Transport": []string{"websocket"}}, Body: io.NopCloser(strings.NewReader("fixture"))}, true, nil
}
func (p *smartWSPoolStub) Stats() map[string]any { return map[string]any{} }
func (p *smartWSPoolStub) Close()                {}
func TestSmartWSGatesAndPreservesPreparedProxy(t *testing.T) {
	s, _ := fixtureSmartWSSettings()
	_, e := s.UpdateGroupSmartWS(context.Background(), 1, true, 0)
	if e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	gateway := &OpenAIGatewayService{settingService: s, cfg: cfg}
	stub := &smartWSPoolStub{}
	old := groupSmartWSUpstreamPool
	groupSmartWSUpstreamPool = stub
	defer func() { groupSmartWSUpstreamPool = old }()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	c.Set("api_key", &APIKey{ID: 9})
	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{ID: 1, Platform: PlatformOpenAI, Status: "active", Hydrated: true})
	ctx = context.WithValue(ctx, ctxkey.UserID, int64(7))
	ctx, attempt := beginGroupSmartWSAttempt(ctx, c)
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://chatgpt.com/backend-api/codex/responses", bytes.NewBufferString(`{"stream":true}`))
	account := &Account{ID: 11, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{"openai_oauth_responses_websockets_v2_enabled": true}}
	resp, h, e := gateway.tryGroupSmartWS(req, "http://fixture-proxy:1234", account)
	if e != nil || !h || resp == nil || stub.calls != 1 || stub.proxy != "http://fixture-proxy:1234" || stub.scope != "group:1/user:7/key:9" || !attempt.sent.Load() {
		t.Fatalf("gate integration failed: %v %v %v", h, e, stub)
	}
	resp.Body.Close()
	account.Extra["openai_ws_force_http"] = true
	_, h, e = gateway.tryGroupSmartWS(req, "", account)
	if h || e != nil || stub.calls != 1 {
		t.Fatal("force HTTP ignored")
	}
}
func TestSmartWSSentFailureNeverUnwrapsIntoFailover(t *testing.T) {
	attempt := &groupSmartWSAttempt{clientContext: context.Background()}
	attempt.sent.Store(true)
	failure := &UpstreamFailoverError{StatusCode: 503}
	err := finishGroupSmartWSAttempt(attempt, failure)
	var replay *UpstreamFailoverError
	if errors.As(err, &replay) {
		t.Fatal("sent WS generation re-entered failover")
	}
	var sent *PluginTransportError
	if !errors.As(err, &sent) || !sent.RequestSent {
		t.Fatalf("missing sent marker: %v", err)
	}
}
func TestSmartWSHTTPRecoveryBoundedAndRespectsEffects(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		want         bool
	}{
		{"plain", "", true}, {"function", `,"tools":[{"type":"function"}]`, true},
		{"hosted_effect", `,"tools":[{"type":"computer_use_preview"}]`, false},
		{"continuation", `,"previous_response_id":"previous"`, false}, {"stored", `,"store":true`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			request, _ := http.NewRequest("POST", "https://chatgpt.com/backend-api/codex/responses", bytes.NewBufferString(`{"stream":true`+tc.fields+`}`))
			attempt := &groupSmartWSAttempt{httpFallbackEnabled: true, request: request, accountID: 8, clientContext: context.Background()}
			attempt.sent.Store(true)
			attempt.transportFailure.Store(&smartws.SentError{Err: io.ErrUnexpectedEOF, TransportFailure: true, BeforeOutput: true})
			ctx := context.WithValue(context.Background(), groupSmartWSAttemptKey{}, attempt)
			got := prepareGroupSmartWSHTTPFallback(ctx, c, &Account{ID: 8}, io.ErrUnexpectedEOF)
			if got != tc.want {
				t.Fatalf("recovery=%v want=%v", got, tc.want)
			}
			if got && prepareGroupSmartWSHTTPFallback(ctx, c, &Account{ID: 8}, io.ErrUnexpectedEOF) {
				t.Fatal("second HTTP replay allowed")
			}
		})
	}
}
func TestSmartWSHTTPRecoveryStopsAfterClientOutputOrCancellation(t *testing.T) {
	for _, mode := range []string{"output", "cancel", "after_upstream_output"} {
		t.Run(mode, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			request, _ := http.NewRequest("POST", "https://chatgpt.com/backend-api/codex/responses", bytes.NewBufferString(`{"stream":true}`))
			client, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempt := &groupSmartWSAttempt{httpFallbackEnabled: true, request: request, accountID: 8, clientContext: client}
			attempt.sent.Store(true)
			attempt.transportFailure.Store(&smartws.SentError{Err: io.ErrUnexpectedEOF, TransportFailure: true, BeforeOutput: mode != "after_upstream_output"})
			if mode == "output" {
				MarkResponseCommitted(c)
			}
			if mode == "cancel" {
				cancel()
			}
			ctx := context.WithValue(context.Background(), groupSmartWSAttemptKey{}, attempt)
			if prepareGroupSmartWSHTTPFallback(ctx, c, &Account{ID: 8}, io.ErrUnexpectedEOF) {
				t.Fatal("unsafe recovery allowed")
			}
		})
	}
}
