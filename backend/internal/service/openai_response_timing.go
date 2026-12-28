package service

import (
	"github.com/gin-gonic/gin"
	"time"
)

// The same downstream clock spans attempts. The upstream TTFT field remains
// independent: it is used by account scheduling, not as the acknowledgement.
const happyStartKey = "gateway.responses.forward_started"

func beginResponseTiming(c *gin.Context, start time.Time) {
	if c == nil || c.Request == nil || c.Request.URL == nil || c.Request.URL.Path != "/v1/responses" {
		return
	}
	if _, exists := c.Get(happyStartKey); !exists {
		c.Set(happyStartKey, start)
	}
}
func finishResponseTiming(c *gin.Context, result *OpenAIForwardResult) {
	if c == nil || result == nil || !result.Stream {
		return
	}
	t, _ := c.Get("happy_first_response_at")
	ack, ok := t.(time.Time)
	if !ok {
		return
	}
	t, _ = c.Get(happyStartKey)
	start, ok := t.(time.Time)
	if !ok || start.After(ack) {
		return
	}
	elapsed := time.Since(start)
	if elapsed < ack.Sub(start) {
		return
	}
	ms := int(ack.Sub(start).Milliseconds())
	result.FirstResponseMs = &ms
	if value, _ := c.Get("happy_first_text_at"); value != nil {
		if text, ok := value.(time.Time); ok && !text.Before(ack) && text.Sub(start) <= elapsed {
			textMS := int(text.Sub(start).Milliseconds())
			result.FirstTextMs = &textMS
		}
	}
	// Include time spent in failed upstream attempts so a receipt or the
	// first text cannot appear later than the total duration on retries.
	if elapsed > result.Duration {
		result.Duration = elapsed
	}
}
