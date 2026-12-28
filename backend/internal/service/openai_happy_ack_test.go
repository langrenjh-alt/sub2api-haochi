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

const happyTestText = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"你好\"}\n\n"
const happyTestEnd = "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_happytest\",\"status\":\"completed\",\"usage\":{\"input_tokens\":7,\"output_tokens\":3}}}\n\n"
const happyTest429 = "data: {\"type\":\"response.failed\",\"response\":{\"id\":\"resp_retrytest\",\"status\":\"failed\",\"error\":{\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Rate limit reached\"}}}\n\n"

type happyRecorder struct {
	*httptest.ResponseRecorder
	start  time.Time
	frames []string
	offset int
	fail   bool
}

func (w *happyRecorder) Write(p []byte) (int, error) {
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(p)
}
func (w *happyRecorder) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *happyRecorder) Flush() {
	for _, line := range strings.Split(w.Body.String()[w.offset:], "\n") {
		if strings.HasPrefix(line, "data: ") {
			w.frames = append(w.frames, fmt.Sprintf("%dms %s", time.Since(w.start).Milliseconds(), line))
		}
	}
	w.offset = w.Body.Len()
	w.ResponseRecorder.Flush()
}
func happyTestContext() (*gin.Context, *happyRecorder, *Account) {
	w := &happyRecorder{ResponseRecorder: httptest.NewRecorder(), start: time.Now()}
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	c.Set("test_request_start", w.start)
	return c, w, &Account{ID: 101, Type: AccountTypeOAuth, Platform: PlatformOpenAI}
}
func happyTestRun(c *gin.Context, a *Account, body io.ReadCloser, pass bool) (*int, int, error) {
	s := &OpenAIGatewayService{cfg: &config.Config{}}
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}}, Body: body}
	defer body.Close()
	start := c.GetTime("test_request_start")
	if pass {
		r, e := s.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, a, start, "gpt-6.3-astra", "gpt-6.3-astra")
		if r == nil {
			return nil, 0, e
		}
		return r.firstTokenMs, r.usage.OutputTokens, e
	}
	r, e := s.handleStreamingResponse(c.Request.Context(), resp, c, a, start, "gpt-6.3-astra", "gpt-6.3-astra")
	if r == nil {
		return nil, 0, e
	}
	return r.firstTokenMs, r.usage.OutputTokens, e
}
func TestHappyAckTimeline(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		off, early, pass, delta bool
		headers, text, expect   int
	}{
		{"off", true, false, false, false, 800, 2000, 0},
		{"connected", false, false, false, false, 800, 2000, 800},
		{"accepted", false, true, false, false, 800, 2000, 500},
		{"fast", false, true, false, false, 70, 200, 0},
		{"fast_off", true, false, false, false, 70, 200, 0},
		{"fast_normal", false, false, false, false, 70, 200, 0},
		{"timer_native", false, false, false, false, 50, 800, 500},
		{"timer_pass", false, false, true, true, 50, 800, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, w, a := happyTestContext()
			var ack *happyAck
			if !tc.off {
				ack = &happyAck{start: w.start, deadline: w.start.Add(500 * time.Millisecond), early: tc.early, delta: tc.delta}
				c.Set(happyAckKey, ack)
			}
			stop := ack.duringHeaderWait(c)
			time.Sleep(time.Duration(tc.headers) * time.Millisecond)
			stop()
			rd, wr := io.Pipe()
			go func() {
				defer wr.Close()
				io.WriteString(wr, "data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_happytest\"}}\n\n")
				time.Sleep(time.Until(w.start.Add(time.Duration(tc.text) * time.Millisecond)))
				io.WriteString(wr, happyTestText+happyTestEnd)
			}()
			tt, usage, err := happyTestRun(c, a, rd, tc.pass)
			t.Logf("frames=%v output=%d", w.frames, usage)
			require.NoError(t, err)
			require.NotNil(t, tt)
			require.Equal(t, 3, usage)
			require.InDelta(t, tc.text, *tt, 115)
			if tc.expect == 0 {
				require.NotContains(t, w.Body.String(), "gateway.status")
				return
			}
			require.Equal(t, 1, strings.Count(w.Body.String(), "event: gateway.status"))
			require.Contains(t, w.Body.String(), happyFrame(tc.early, tc.delta))
			when, ok := c.Get("happy_first_response_at")
			require.True(t, ok)
			require.InDelta(t, tc.expect, when.(time.Time).Sub(w.start).Milliseconds(), 125)
		})
	}
}
func TestHappyAckRetrySafety(t *testing.T) {
	for _, pass := range []bool{false, true} {
		t.Run(fmt.Sprint(pass), func(t *testing.T) {
			c, w, a := happyTestContext()
			ack := &happyAck{start: w.start, deadline: w.start}
			c.Set(happyAckKey, ack)
			run := func(payload string) (*int, int, error) {
				return happyTestRun(c, a, io.NopCloser(strings.NewReader(payload)), pass)
			}
			_, n, err := run(happyTest429)
			require.Zero(t, n)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c))
			require.False(t, HappyReplayBlocked(c))
			require.Equal(t, happyFrame(false, false), w.Body.String())
			a.ID++
			_, n, err = run(happyTestText + happyTestEnd)
			require.NoError(t, err)
			require.Equal(t, 3, n)
			require.Equal(t, 1, strings.Count(w.Body.String(), "event: gateway.status"))
			// response.completed can legitimately contain the same final text.
			require.Equal(t, 1, strings.Count(w.Body.String(), `"type":"response.output_text.delta"`))
			require.Equal(t, 1, strings.Count(w.Body.String(), `"type":"response.completed"`))
			require.Contains(t, w.Body.String(), `"delta":"你好"`)
			require.True(t, HappyReplayBlocked(c))
			t.Logf("retry frames=%v", w.frames)
		})
	}
}
func TestHappyAckGuards(t *testing.T) {
	for _, frame := range []string{happyTestText, "data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{\"}\n\n", "data: {\"type\":\"response.in_progress\",\"response\":{\"usage\":{\"input_tokens\":5}}}\n\n"} {
		c, w, a := happyTestContext()
		ack := &happyAck{start: w.start, deadline: w.start}
		c.Set(happyAckKey, ack)
		_, _, _ = happyTestRun(c, a, io.NopCloser(strings.NewReader(frame+happyTest429)), false)
		require.True(t, HappyReplayBlocked(c))
	}
	t.Run("status before and after", func(t *testing.T) {
		for _, sent := range []bool{false, true} {
			c, w, _ := happyTestContext()
			if sent {
				(&happyAck{}).emit(c, true)
			}
			writeOpenAIJSONError(c, 429, gin.H{"error": gin.H{"type": "rate_limit_error", "message": "rate limit"}})
			if sent {
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "response.failed")
				require.Equal(t, 1, strings.Count(w.Body.String(), "event: response.failed"))
			} else {
				require.Equal(t, 429, w.Code)
				require.NotContains(t, w.Body.String(), "gateway.status")
			}
		}
	})
	t.Run("cancel", func(t *testing.T) {
		c, w, _ := happyTestContext()
		ctx, cancel := context.WithCancel(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		a := &happyAck{early: true, deadline: time.Now().Add(5 * time.Millisecond)}
		stop := a.duringHeaderWait(c)
		cancel()
		time.Sleep(20 * time.Millisecond)
		stop()
		require.Empty(t, w.Body.String())
	})
	t.Run("write error", func(t *testing.T) {
		c, w, _ := happyTestContext()
		w.fail = true
		a := &happyAck{}
		c.Set(happyAckKey, a)
		a.emit(c, true)
		require.True(t, HappyReplayBlocked(c))
	})
}

func TestHappyAckClockAcrossRetries(t *testing.T) {
	c, w, _ := happyTestContext()
	start := w.start.Add(-2200 * time.Millisecond)
	beginResponseTiming(c, start)
	beginResponseTiming(c, w.start)
	c.Set("happy_first_response_at", start.Add(500*time.Millisecond))
	c.Set("happy_first_text_at", start.Add(2*time.Second))
	tt := 400
	r := &OpenAIForwardResult{Stream: true, Duration: 450 * time.Millisecond, FirstTokenMs: &tt}
	finishResponseTiming(c, r)
	require.Equal(t, 500, *r.FirstResponseMs)
	require.Equal(t, 2000, *r.FirstTextMs)
	require.Equal(t, 400, *r.FirstTokenMs)
	require.GreaterOrEqual(t, r.Duration, 2200*time.Millisecond)
	nonstream := &OpenAIForwardResult{}
	finishResponseTiming(c, nonstream)
	require.Nil(t, nonstream.FirstResponseMs)
}

func TestHappyAckScope(t *testing.T) {
	s := &OpenAIGatewayService{}
	for _, tc := range []string{"bridge", "websocket", "nonstream", "api-key", "compact", "chat", "allowed"} {
		t.Run(tc, func(t *testing.T) {
			c, w, a := happyTestContext()
			switch tc {
			case "bridge":
				c.Request.Header.Set("X-Gateway-No-Ack", "1")
			case "websocket":
				SetOpenAIClientTransport(c, OpenAIClientTransportWS)
			case "api-key":
				a.Type = AccountTypeAPIKey
			case "compact":
				c.Request.URL.Path = "/v1/responses/compact"
			case "chat":
				c.Request.URL.Path = "/v1/chat/completions"
			}
			s.PrepareHappyAck(c, a, tc != "nonstream", w.start)
			_, ok := c.Get(happyAckKey)
			require.Equal(t, tc == "allowed", ok)
		})
	}
}
