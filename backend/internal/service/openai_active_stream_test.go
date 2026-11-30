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

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestActiveStreamSilentUpstream(t *testing.T) {
	for _, kind := range []string{"responses", "passthrough", "chat", "bridge"} {
		for _, enabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", kind, enabled), func(t *testing.T) {
				setEarlyTestConfig(t, enabled, OpenAITTFTModeSemantic)
				rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
				start := time.Now()
				s := &OpenAIGatewayService{}
				closeStream := s.StartOpenAIActiveStream(c, start, "gpt-5.4", kind == "chat" || kind == "bridge")
				// No HTTP headers or event exists until well after the target deadline.
				time.Sleep(350 * time.Millisecond)
				body := earlyCreated + earlyReasoning + earlyText + earlyCompleted
				if kind == "chat" {
					body = earlyRole + earlyChatBody
				}
				ttft, usage, err := callEarlyHandler(kind, c, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, start, 100)
				closeStream()
				require.NoError(t, err)
				require.NotNil(t, ttft)
				require.GreaterOrEqual(t, *ttft, 340)
				require.Equal(t, 3, usage)
				first := rec.first.Sub(start)
				if enabled {
					require.Less(t, first, 300*time.Millisecond)
				} else {
					require.GreaterOrEqual(t, first, 340*time.Millisecond)
				}
				require.Contains(t, rec.Body.String(), "REAL_BODY")
				if enabled && (kind == "responses" || kind == "passthrough") {
					require.Contains(t, rec.Body.String(), "sub2api.gateway_ready")
					require.Contains(t, rec.Body.String(), `"id":"resp_real"`)
				}
				t.Logf("path=%s enabled=%v first_ms=%d upstream_ttft_ms=%d usage=%d", kind, enabled, first.Milliseconds(), *ttft, usage)
			})
		}
	}
}

func TestActiveStreamFastBodyAndRole(t *testing.T) {
	for _, chat := range []bool{false, true} {
		t.Run(fmt.Sprint(chat), func(t *testing.T) {
			setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
			rec := &earlyRecorder{ResponseRecorder: httptest.NewRecorder()}
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", "/", nil)
			start := time.Now()
			closeStream := (&OpenAIGatewayService{}).StartOpenAIActiveStream(c, start, "m", chat)
			pre, body := earlyCreated, earlyText+earlyCompleted
			if chat {
				pre, body = earlyRole, earlyChatBody
			}
			c.Header("Content-Type", "text/event-stream")
			_, err := c.Writer.WriteString(pre)
			require.NoError(t, err)
			time.Sleep(20 * time.Millisecond)
			_, err = c.Writer.WriteString(body)
			require.NoError(t, err)
			c.Writer.Flush()
			closeStream()
			require.Less(t, rec.first.Sub(start), 100*time.Millisecond)
			require.NotContains(t, rec.Body.String(), "gateway")
			require.Contains(t, rec.Body.String(), "REAL_BODY")
		})
	}
}

func TestActiveStreamErrorsAndCancellation(t *testing.T) {
	for _, chat := range []bool{false, true} {
		for _, delay := range []time.Duration{0, 180 * time.Millisecond} {
			t.Run(fmt.Sprintf("%v/%s", chat, delay), func(t *testing.T) {
				setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest("POST", "/", nil)
				closeStream := (&OpenAIGatewayService{}).StartOpenAIActiveStream(c, time.Now(), "m", chat)
				time.Sleep(delay)
				// Synthetic bytes must not inhibit an account failover while real output is absent.
				require.False(t, c.Writer.Written())
				require.Equal(t, -1, c.Writer.Size())
				c.JSON(429, gin.H{"error": gin.H{"type": "rate_limit_error", "message": "try later"}})
				closeStream()
				if delay == 0 {
					require.Equal(t, 429, rec.Code)
					require.NotContains(t, rec.Body.String(), "data:")
				} else {
					require.Equal(t, 200, rec.Code)
					require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
					if chat {
						require.Contains(t, rec.Body.String(), "[DONE]")
					} else {
						require.Contains(t, rec.Body.String(), "response.failed")
					}
				}
			})
		}
	}
	t.Run("cancel", func(t *testing.T) {
		setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		ctx, cancel := context.WithCancel(context.Background())
		c.Request = httptest.NewRequest("POST", "/", nil).WithContext(ctx)
		closeStream := (&OpenAIGatewayService{}).StartOpenAIActiveStream(c, time.Now(), "m", false)
		cancel()
		closeStream()
		time.Sleep(130 * time.Millisecond)
		require.Empty(t, rec.Body.String())
	})
}

func TestActiveStreamFragmentedFramesAndIDs(t *testing.T) {
	setEarlyTestConfig(t, true, OpenAITTFTModeSemantic)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/", nil)
	closeStream := (&OpenAIGatewayService{}).StartOpenAIActiveStream(c, time.Now(), "m", true)
	// A half-written upstream frame must never straddle the timer's prefix.
	_, err := c.Writer.WriteString(earlyRole[:35])
	require.NoError(t, err)
	time.Sleep(180 * time.Millisecond)
	_, err = c.Writer.WriteString(earlyRole[35:] + earlyChatBody)
	require.NoError(t, err)
	closeStream()
	ids := map[string]bool{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "[DONE]" {
			continue
		}
		require.True(t, gjson.Valid(data), line)
		if gjson.Get(data, "object").String() == "chat.completion.chunk" {
			ids[gjson.Get(data, "id").String()] = true
		}
	}
	require.Len(t, ids, 1)
	require.Contains(t, rec.Body.String(), "REAL_BODY")
}
