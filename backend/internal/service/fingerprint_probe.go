package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
)

// Errors use stable categories only: neither raw response text nor account secrets
// belong in persistent history. No gateway selection or public detector endpoint.
func (r *FingerprintRunner) probe(ctx context.Context, j fingerprintJob) (fp.Verdict, time.Duration) {
	unknown := func(reason string) fp.Verdict { return fp.Verdict{Status: fp.Unknown, Reason: reason} }
	bank, err := fp.Load()
	if err != nil {
		return unknown("reference_unavailable"), 0
	}
	if !bank.Supports(j.Model) {
		return unknown("no_reference"), 0
	}
	a, err := r.accounts.GetByID(ctx, j.AccountID)
	if err != nil || a == nil || !a.IsOpenAIOAuth() || !a.CanFingerprintMonitor() || a.IsShadow() || a.IsOpenAIPersonalAccessToken() || a.IsOpenAIAgentIdentity() {
		return unknown("ineligible"), 0
	}
	if a.ProxyID != nil && a.Proxy == nil {
		return unknown("proxy_unavailable"), 0
	}
	token, err := r.tokens.GetAccessToken(ctx, a)
	if err != nil || token == "" {
		return unknown("oauth_unavailable"), 0
	}
	challenges, err := lmfpd.GenerateChallenges(3)
	if err != nil {
		return unknown("challenge_error"), 0
	}
	samples := make([]lmfpd.Output, 0, 3)
	// The job lease bounds this account to one monitor lane independently of all business slots.
	for _, c := range challenges {
		owned, err := r.store.Owns(ctx, j)
		if err != nil || !owned {
			return unknown("cancelled"), 0
		}
		reply, reason, delay := r.sendChallenge(ctx, a, token, j.Model, c.Prompt)
		if reason != "" {
			return unknown(reason), delay
		}
		samples = append(samples, lmfpd.Output{Text: reply, ExpectedCount: c.ExpectedCount})
	}
	return bank.Score(j.Model, samples), 0
}

func (r *FingerprintRunner) sendChallenge(ctx context.Context, a *Account, token, model, prompt string) (string, string, time.Duration) {
	// Request the same model mapping and transport identity that users of this account get.
	upstreamModel := normalizeOpenAIModelForUpstream(a, a.GetMappedModel(model))
	body, err := lmfpd.BuildRequest(lmfpd.DetectConfig{BaseURL: "https://chatgpt.com/backend-api/codex", APIKey: token, Model: upstreamModel, API: lmfpd.APIResponses}, prompt)
	if err != nil {
		return "", "request_error", 0
	}
	body.Body["instructions"] = "Follow the user's number-writing instructions. Do not use tools."
	return r.sendMonitorBody(ctx, a, token, body.Body)
}

func (r *FingerprintRunner) sendMonitorBody(ctx context.Context, a *Account, token string, body any) (string, string, time.Duration) {
	data, err := json.Marshal(body)
	if err != nil {
		return "", "request_error", 0
	}
	req, err := http.NewRequestWithContext(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI), "POST", chatgptCodexAPIURL, bytes.NewReader(data))
	if err != nil {
		return "", "request_error", 0
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	canonical := resolveCodexOutboundIdentity("")
	req.Header.Set("Originator", canonical.originator)
	req.Header.Set("User-Agent", canonical.userAgent)
	setOpenAIChatGPTAccountHeaders(req.Header, a)
	enforceCodexIdentityHeadersWithUA(req.Header, a.GetOpenAIUserAgent())
	a.ApplyHeaderOverrides(ctx, req.Header)
	proxyURL := ""
	if a.Proxy != nil {
		proxyURL = a.Proxy.URL()
	}
	resp, err := r.sendMonitorHTTP(req, proxyURL, a)
	if err != nil {
		return "", "transport_error", 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Sprintf("http_%d", resp.StatusCode), fingerprintRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	text, err := readFingerprintResponse(resp.Body)
	if err != nil {
		return "", "invalid_stream", 0
	}
	return text, "", 0
}

func (r *FingerprintRunner) sendMonitorHTTP(req *http.Request, proxyURL string, a *Account) (*http.Response, error) {
	// Honor the account's OAuth plugin route and identity, without advertising
	// its business-slot ceiling to an out-of-process transport.
	if r.plugins != nil {
		probeAccount := *a
		probeAccount.Concurrency = 0
		if resp, handled, err := r.plugins.RoundTripOpenAIOAuth(req.Context(), req, proxyURL, &probeAccount); handled {
			return resp, err
		}
	}
	return r.transport.DoWithTLS(req, proxyURL, a.ID, 1, r.profiles.ResolveTLSProfile(a))
}
func readFingerprintResponse(rd io.Reader) (string, error) {
	// Only assistant output_text; reasoning, tool calls, echoed model names and
	// truncated/error streams must never become positive evidence.
	sc := bufio.NewScanner(io.LimitReader(rd, 2<<20))
	sc.Buffer(make([]byte, 4096), 1<<20)
	var text strings.Builder
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var e struct {
			Type     string `json:"type"`
			Delta    string `json:"delta"`
			Response struct {
				Status string `json:"status"`
				Output []struct {
					Type    string `json:"type"`
					Role    string `json:"role"`
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"output"`
			} `json:"response"`
		}
		raw := strings.TrimSpace(line[5:])
		if raw == "[DONE]" {
			break
		}
		if json.Unmarshal([]byte(raw), &e) != nil {
			return "", errors.New("invalid event")
		}
		switch e.Type {
		case "response.output_text.delta":
			text.WriteString(e.Delta)
			if text.Len() > 64<<10 {
				return "", errors.New("reply too long")
			}
		case "error", "response.failed", "response.incomplete", "response.refusal.delta":
			return "", errors.New("incomplete response")
		case "response.completed":
			if e.Response.Status != "" && e.Response.Status != "completed" {
				return "", errors.New("incomplete response")
			}
			if text.Len() == 0 {
				for _, o := range e.Response.Output {
					if o.Type == "message" && o.Role == "assistant" {
						for _, c := range o.Content {
							if c.Type == "output_text" {
								text.WriteString(c.Text)
							}
						}
					}
				}
			}
			if text.Len() == 0 || text.Len() > 64<<10 {
				return "", errors.New("empty or oversized output")
			}
			return text.String(), nil
		}
	}
	return "", errors.New("missing completed event")
}
