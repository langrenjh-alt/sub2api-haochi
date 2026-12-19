//go:build unit

package service

import (
	"context"
	"fmt"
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

func TestEarlyStreamSettingsAndDistribution(t *testing.T) {
	c := parseOpenAIEarlyStreamConfig(nil)
	require.Equal(t, openAIEarlyStreamConfig{Mode: "random", DelayMS: 1000}, c)
	counts := map[int]int{}
	for i := 0; i < 10000; i++ {
		lo, hi := openAIEarlyStreamBucket(i)
		require.Greater(t, hi, lo)
		counts[lo]++
	}
	require.Equal(t, map[int]int{1000: 9500, 4000: 300, 7000: 190, 10000: 10}, counts)
	for _, c := range []openAIEarlyStreamConfig{{true, "fixed", 0}, {true, "fixed", 60001}, {true, "other", 1000}} {
		require.Error(t, c.validate())
	}
	for _, mode := range []string{"fixed", "random"} {
		require.NoError(t, (openAIEarlyStreamConfig{true, mode, 1000}).validate())
	}
}

func TestEarlyStreamRuntimeSettings(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	svc := NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIEarlyStreamEnabled: "true", SettingKeyOpenAIEarlyStreamMode: "fixed", SettingKeyOpenAIEarlyStreamDelayMS: "2300"}}, &config.Config{})
	for i := 0; i < 2; i++ {
		require.Equal(t, openAIEarlyStreamConfig{true, "fixed", 2300}, svc.getGatewayForwardingSettingsCached(context.Background()).earlyStream)
	}
}

func TestEarlyStreamErrors(t *testing.T) {
	for _, kind := range []string{"responses", "passthrough"} {
		for _, delay := range []time.Duration{20 * time.Millisecond, 230 * time.Millisecond} {
			t.Run(fmt.Sprintf("%s/%s", kind, delay), func(t *testing.T) {
				setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
				r, w := io.Pipe()
				defer r.Close()
				go func() {
					defer w.Close()
					_, _ = io.WriteString(w, earlyCreated+earlyReasoning)
					time.Sleep(delay)
					_, _ = io.WriteString(w, "data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_real\",\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"upstream unavailable\"}}}\n\n")
				}()
				rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
				_, _, err := callEarlyHandler(kind, c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: r}, time.Now(), 100)
				require.Error(t, err)
				// These handlers run without StartOpenAIActiveStream. A failed
				// response before any real content remains eligible for failover,
				// even after the configured timer. The explicit writer's error
				// contract is tested by TestActiveStreamErrorsAndCancellation.
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				require.True(t, rec.first.IsZero(), rec.Body.String())
				require.Empty(t, rec.Body.String())
			})
		}
	}
}

type earlyRecorder struct {
	*httptest.ResponseRecorder
	first time.Time
}

func (r *earlyRecorder) Write(b []byte) (int, error) {
	if r.first.IsZero() {
		r.first = time.Now()
	}
	return r.ResponseRecorder.Write(b)
}
func (r *earlyRecorder) WriteString(s string) (int, error) { return r.Write([]byte(s)) }

const earlyReasoning = "data: {\"type\":\"response.output_item.added\",\"sequence_number\":1,\"output_index\":0,\"item\":{\"id\":\"rs_real\",\"type\":\"reasoning\",\"summary\":[]}}\n\n"
const earlyCreated = "data: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":\"resp_real\",\"model\":\"gpt-5.4\",\"created_at\":1}}\n\n"
const earlyText = "data: {\"type\":\"response.output_text.delta\",\"sequence_number\":2,\"output_index\":1,\"content_index\":0,\"item_id\":\"msg_real\",\"delta\":\"REAL_BODY\"}\n\n"
const earlyCompleted = "data: {\"type\":\"response.completed\",\"sequence_number\":3,\"response\":{\"id\":\"resp_real\",\"model\":\"gpt-5.4\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"id\":\"msg_real\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"REAL_BODY\",\"annotations\":[]}]}],\"usage\":{\"input_tokens\":7,\"output_tokens\":3}}}\n\n"
const earlyRole = "data: {\"id\":\"chatcmpl_real\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-5.4\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"},\"finish_reason\":null}]}\n\n"
const earlyChatBody = "data: {\"id\":\"chatcmpl_real\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-5.4\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"REAL_BODY\"},\"finish_reason\":\"stop\"}]}\n\ndata: {\"id\":\"chatcmpl_real\",\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\ndata: [DONE]\n\n"

func setEarlyTestConfig(t *testing.T, enabled bool, mode string) {
	t.Helper()
	old, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{openAITTFTMode: mode, earlyStream: openAIEarlyStreamConfig{enabled, "fixed", 120}, expiresAt: time.Now().Add(time.Minute).UnixNano()})
	t.Cleanup(func() {
		if old == nil {
			old = &cachedGatewayForwardingSettings{}
		}
		gatewayForwardingCache.Store(old)
	})
}

func callEarlyHandler(kind string, c *gin.Context, resp *http.Response, start time.Time, bodyLen int) (*int, int, error) {
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig()}
	a := rawChatCompletionsTestAccount()
	switch kind {
	case "responses":
		r, e := svc.handleStreamingResponse(c.Request.Context(), resp, c, a, start, "gpt-5.4", "gpt-5.4")
		if r == nil {
			return nil, 0, e
		}
		return r.firstTokenMs, r.usage.OutputTokens, e
	case "passthrough":
		r, e := svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, a, start, "gpt-5.4", "gpt-5.4")
		if r == nil {
			return nil, 0, e
		}
		return r.firstTokenMs, r.usage.OutputTokens, e
	case "bridge":
		r, e := svc.handleChatStreamingResponse(resp, c, a, "gpt-5.4", "gpt-5.4", "gpt-5.4", start, bodyLen)
		if r == nil {
			return nil, 0, e
		}
		return r.FirstTokenMs, r.Usage.OutputTokens, e
	default:
		r, e := svc.streamRawChatCompletions(c, resp, a, "gpt-5.4", "gpt-5.4", "gpt-5.4", nil, nil, start, bodyLen)
		if r == nil {
			return nil, 0, e
		}
		return r.FirstTokenMs, r.Usage.OutputTokens, e
	}
}

func earlyFixture(kind string, delay time.Duration) io.ReadCloser {
	r, w := io.Pipe()
	go func() {
		defer w.Close()
		pre := earlyCreated + earlyReasoning
		body := earlyText + earlyCompleted
		if kind == "chat" {
			pre = earlyRole
			body = earlyChatBody
		}
		if _, err := io.WriteString(w, pre); err != nil {
			return
		}
		time.Sleep(delay)
		_, _ = io.WriteString(w, body)
	}()
	return r
}

func TestEarlyStreamProtocols(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, kind := range []string{"responses", "passthrough", "chat", "bridge"} {
		for _, test := range []string{"fixed", "off", "fast_body", "large_guard", "visible"} {
			t.Run(kind+"/"+test, func(t *testing.T) {
				mode := OpenAITTFTModeSemantic
				if test == "visible" {
					mode = OpenAITTFTModeVisible
				}
				setEarlyTestConfig(t, test != "off", mode)
				delay := 350 * time.Millisecond
				if test == "fast_body" {
					delay = 15 * time.Millisecond
				}
				bodyLen := 100
				if test == "large_guard" {
					bodyLen = 65536
				}
				r := earlyFixture(kind, delay)
				defer r.Close()
				rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
				start := time.Now()
				ttft, usage, err := callEarlyHandler(kind, c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: r}, start, bodyLen)
				require.NoError(t, err)
				require.NotNil(t, ttft)
				require.Equal(t, 3, usage)
				require.Contains(t, rec.Body.String(), "REAL_BODY")
				elapsed := rec.first.Sub(start).Milliseconds()
				if test == "fast_body" {
					require.Less(t, elapsed, int64(110))
				} else if kind == "responses" || kind == "passthrough" || test == "large_guard" {
					// Direct Responses and guarded bodies wait for real output.
					require.GreaterOrEqual(t, elapsed, int64(320))
				} else if kind == "chat" && test != "off" {
					require.InDelta(t, 120, elapsed, 65)
				} else {
					// The bridge forwards the role immediately, as does raw chat
					// with its timer disabled.
					require.Less(t, elapsed, int64(110))
				}
				if test == "visible" && (kind == "responses" || kind == "passthrough") {
					require.GreaterOrEqual(t, *ttft, 320)
				} else {
					require.Less(t, *ttft, 100)
				}
				t.Logf("path=%s case=%s upstream_ttft_ms=%d downstream_first_write_ms=%d usage=7/3", kind, test, *ttft, elapsed)
			})
		}
	}
}

// The upstream role event must be released on the preamble timer even
// while the scanner is waiting for the next line. A stalled stream must
// still terminate with the original upstream timeout, not a fabricated DONE.
func TestEarlyStreamChatWithUpstreamIdleTimeout(t *testing.T) {
	setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
	rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	svc := &OpenAIGatewayService{cfg: ccIdleTimeoutTestConfig(1)}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: newHangingUpstreamBody(t, earlyRole)}
	start := time.Now()
	var err error
	elapsed := requireReturnsWithin(t, 5*time.Second, func() {
		_, err = svc.streamRawChatCompletions(c, resp, rawChatCompletionsTestAccount(), "gpt-5.4", "gpt-5.4", "gpt-5.4", nil, nil, start, 100)
	})
	require.ErrorIs(t, err, errAnthropicNativeStreamIdle)
	require.GreaterOrEqual(t, elapsed, 900*time.Millisecond)
	require.Contains(t, rec.Body.String(), `"role":"assistant"`)
	require.NotContains(t, rec.Body.String(), "[DONE]")
	require.GreaterOrEqual(t, rec.first.Sub(start), 100*time.Millisecond)
	require.Less(t, rec.first.Sub(start), 900*time.Millisecond)
}

func TestEarlyStreamTwoHop(t *testing.T) {
	for _, kind := range []string{"responses", "passthrough", "chat", "bridge"} {
		t.Run(kind, func(t *testing.T) {
			setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
			upErr := make(chan error, 1)
			upper := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, _ := gin.CreateTestContext(w)
				c.Request = r
				body := earlyFixture(kind, 350*time.Millisecond)
				defer body.Close()
				_, _, err := callEarlyHandler(kind, c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: body}, time.Now(), 100)
				upErr <- err
			}))
			defer upper.Close()
			start := time.Now()
			resp, err := http.Get(upper.URL)
			require.NoError(t, err)
			defer resp.Body.Close()
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			lowerKind := "responses"
			if kind == "chat" || kind == "bridge" {
				lowerKind = "chat"
			}
			ttft, usage, err := callEarlyHandler(lowerKind, c, resp, start, 100)
			require.NoError(t, err)
			require.NoError(t, <-upErr)
			require.NotNil(t, ttft)
			switch kind {
			case "responses", "passthrough":
				require.GreaterOrEqual(t, *ttft, 320)
			case "bridge":
				require.Less(t, *ttft, 110)
			case "chat":
				require.InDelta(t, 120, *ttft, 80)
			}
			require.Equal(t, 3, usage)
			require.Contains(t, rec.Body.String(), "REAL_BODY")
			t.Logf("two_hop=%s downstream_ttft_ms=%d body_at_ms=350 usage=7/3", kind, *ttft)
		})
	}
}

func TestEarlyStreamNoPartialEventAndCancellation(t *testing.T) {
	setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
	ctx, cancel := context.WithCancel(context.Background())
	r, w := io.Pipe()
	defer w.Close()
	svc := &OpenAIGatewayService{}
	early := svc.newEarlyStream(ctx, time.Now())
	scanner := newOpenAITimedScanner(svc.newUpstreamSSEScanner(r), r, early, func() {})
	cancel()
	require.False(t, scanner.Scan())
	require.ErrorIs(t, scanner.Err(), context.Canceled)
	scanner.Close()
	for _, kind := range []string{"responses", "passthrough"} {
		t.Run(kind, func(t *testing.T) {
			r, w := io.Pipe()
			defer r.Close()
			go func() {
				defer w.Close()
				_, _ = io.WriteString(w, earlyCreated+strings.TrimSuffix(earlyReasoning, "\n\n"))
				time.Sleep(230 * time.Millisecond)
				_, _ = io.WriteString(w, "\n\n"+earlyText+earlyCompleted)
			}()
			rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			start := time.Now()
			_, _, err := callEarlyHandler(kind, c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: r}, start, 100)
			require.NoError(t, err)
			require.GreaterOrEqual(t, rec.first.Sub(start).Milliseconds(), int64(210))
			require.Contains(t, rec.Body.String(), earlyReasoning)
		})
	}
	fmt.Println("EARLY_STREAM_CANCEL_AND_FRAME_BOUNDARIES=PASS")
}
