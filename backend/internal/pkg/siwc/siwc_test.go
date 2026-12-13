package siwc

import (
	"net/url"
	"strings"
	"testing"
)

func TestCodeChallengeS256RFCVector(t *testing.T) {
	// RFC 7636 Appendix B vector.
	got := CodeChallengeS256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk")
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got != want {
		t.Fatalf("challenge = %q, want %q", got, want)
	}
}

func TestBuildAuthorizeURL(t *testing.T) {
	ep := DefaultEndpoints()
	authURL, err := BuildAuthorizeURL(ep, AuthorizeParams{
		ClientID:      DynamicClientID,
		AgentNameHint: "sub2api",
		HostID:        "urn:uuid:0b6f4c2a-3d1f-4a4e-9d2b-7a1c5e9f8a11",
		RedirectURI:   DefaultRedirectURI,
		State:         "state-1",
		Nonce:         "nonce-1",
		CodeChallenge: "challenge-1",
	})
	if err != nil {
		t.Fatalf("BuildAuthorizeURL: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Path != "/api/accounts/authorize" {
		t.Fatalf("path = %q", parsed.Path)
	}
	q := parsed.Query()
	checks := map[string]string{
		"client_id":             DynamicClientID,
		"agent_name_hint":       "sub2api",
		"ext_agent_host_id":     "urn:uuid:0b6f4c2a-3d1f-4a4e-9d2b-7a1c5e9f8a11",
		"response_type":         "code",
		"redirect_uri":          DefaultRedirectURI,
		"resource":              DefaultResource,
		"state":                 "state-1",
		"nonce":                 "nonce-1",
		"code_challenge_method": "S256",
		"code_challenge":        "challenge-1",
	}
	for key, want := range checks {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if scope := q.Get("scope"); scope != Scopes {
		t.Errorf("scope = %q", scope)
	}
}

func TestBuildAuthorizeURLValidation(t *testing.T) {
	ep := DefaultEndpoints()
	base := AuthorizeParams{
		ClientID:      DynamicClientID,
		State:         "s",
		Nonce:         "n",
		CodeChallenge: "c",
	}
	cases := []struct {
		name     string
		redirect string
		wantErr  bool
	}{
		{"loopback ok", "http://127.0.0.1:1455/auth/callback", false},
		{"other port ok", "http://127.0.0.1:38271/auth/callback", false},
		{"localhost rejected", "http://localhost:1455/auth/callback", true},
		{"https rejected", "https://127.0.0.1:1455/auth/callback", true},
		{"wrong path rejected", "http://127.0.0.1:1455/callback", true},
		{"missing port rejected", "http://127.0.0.1/auth/callback", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := base
			p.RedirectURI = tc.redirect
			_, err := BuildAuthorizeURL(ep, p)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
	if _, err := BuildAuthorizeURL(ep, AuthorizeParams{ClientID: DynamicClientID, CodeChallenge: "c"}); err == nil {
		t.Fatal("expected missing state/nonce error")
	}
}

func TestParseCallback(t *testing.T) {
	cb, err := ParseCallback("http://127.0.0.1:1455/auth/callback?code=abc&state=st&client_id=oaiapp_x&scope=openid")
	if err != nil {
		t.Fatalf("ParseCallback: %v", err)
	}
	if cb.Code != "abc" || cb.State != "st" || cb.ClientID != "oaiapp_x" {
		t.Fatalf("unexpected callback: %+v", cb)
	}
	bare, err := ParseCallback("code=abc&state=st")
	if err != nil || bare.Code != "abc" || bare.State != "st" {
		t.Fatalf("bare query: %+v err=%v", bare, err)
	}
	denied, err := ParseCallback("http://127.0.0.1:1455/auth/callback?error=access_denied&state=st")
	if err != nil || denied.Error != "access_denied" {
		t.Fatalf("denied: %+v err=%v", denied, err)
	}
	if _, err := ParseCallback("http://127.0.0.1:1455/auth/callback?state=st"); err == nil {
		t.Fatal("expected error for callback without code")
	}
}

func TestSanitizeResponsesBody(t *testing.T) {
	in := []byte(`{"model":"gpt-5.1","stream":false,"store":true,"previous_response_id":"resp_1","temperature":0.3,"max_output_tokens":100,"metadata":{"a":1},"truncation":"auto","user":"u","prompt_cache_retention":"24h","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"tools":[{"type":"function","name":"f"}]}`)
	out, err := SanitizeResponsesBody(in)
	if err != nil {
		t.Fatalf("SanitizeResponsesBody: %v", err)
	}
	s := string(out)
	for _, forbidden := range []string{"previous_response_id", "temperature", "max_output_tokens", "metadata", "truncation", `"user":"u"`, "prompt_cache_retention"} {
		if strings.Contains(s, forbidden) {
			t.Errorf("output still contains %s: %s", forbidden, s)
		}
	}
	if !strings.Contains(s, `"store":false`) || !strings.Contains(s, `"stream":true`) {
		t.Errorf("store/stream not forced: %s", s)
	}
	if !strings.Contains(s, `"input"`) || !strings.Contains(s, `"tools"`) {
		t.Errorf("input/tools must be preserved: %s", s)
	}
	if _, err := SanitizeResponsesBody([]byte("{")); err == nil {
		t.Fatal("expected invalid json error")
	}
}

func TestNewHostID(t *testing.T) {
	id, err := NewHostID()
	if err != nil {
		t.Fatalf("NewHostID: %v", err)
	}
	if !strings.HasPrefix(id, "urn:uuid:") || len(strings.TrimPrefix(id, "urn:uuid:")) != 36 {
		t.Fatalf("unexpected host id %q", id)
	}
}
