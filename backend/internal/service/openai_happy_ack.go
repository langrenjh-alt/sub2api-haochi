package service

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const happyAckKey = "9l9.responses.happyAck"

// Request scoped, not account scoped. Keep the same deadline and one-shot flag
// when switching accounts. No background writer survives the header wait.
type happyAck struct {
	start, deadline          time.Time
	early, delta             bool
	sent, stop, irreversible bool
	writeErr                 error
}

func (s *OpenAIGatewayService) PrepareHappyAck(c *gin.Context, account *Account, stream bool, start time.Time) {
	if !stream || c == nil || c.Request == nil || c.Request.Method != http.MethodPost ||
		c.Request.URL.Path != "/v1/responses" || c.GetHeader("X-Gateway-No-Ack") == "1" ||
		GetOpenAIClientTransport(c) == OpenAIClientTransportWS ||
		account == nil || !account.IsOpenAIOAuth() || IsOpenAISIWCRequest(c) {
		return
	}
	if _, exists := c.Get(happyAckKey); exists {
		return
	}
	enabled, early, delta, delay := s.ResolveHappyFirstToken(c.Request.Context(), getOpenAIGroupIDFromContext(c))
	var ack *happyAck
	if enabled {
		ack = &happyAck{start: start, deadline: start.Add(time.Duration(delay) * time.Millisecond), early: early, delta: delta}
	}
	c.Set(happyAckKey, ack)
}

func happyFor(c *gin.Context, account *Account) *happyAck {
	if account == nil || !account.IsOpenAIOAuth() || c == nil {
		return nil
	}
	v, _ := c.Get(happyAckKey)
	a, _ := v.(*happyAck)
	return a
}

func HappyReplayBlocked(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, _ := c.Get(happyAckKey)
	a, _ := v.(*happyAck)
	return a != nil && (a.irreversible || a.writeErr != nil)
}

func (a *happyAck) pending() bool {
	return a != nil && !a.sent && !a.stop && a.writeErr == nil && !a.irreversible
}

func happyFrame(accepted, delta bool) string {
	status := "upstream_connected"
	if accepted {
		status = "request_accepted"
	}
	if delta {
		return fmt.Sprintf("event: gateway.status.delta\ndata: {\"type\":\"gateway.status.delta\",\"delta\":%q,\"metadata\":{\"gateway_status\":%q}}\n\n", status, status)
	}
	return fmt.Sprintf("event: gateway.status\ndata: {\"type\":\"gateway.status\",\"metadata\":{\"gateway_status\":%q}}\n\n", status)
}

// Do not feed these bytes into upstream event parsing, billing or first-token
// accounting. The existing control writer serializes with heartbeat writes.
func (a *happyAck) emit(c *gin.Context, accepted bool) {
	if !a.pending() || c.Request.Context().Err() != nil || IsResponseCommitted(c) ||
		OpenAICompactKeepaliveAdjustedWrittenSize(c) >= 0 {
		return
	}
	if accepted {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Accel-Buffering", "no")
	}
	if a.writeErr = writeOpenAIEarlyControlFrame(c, happyFrame(accepted, a.delta)); a.writeErr != nil {
		return
	}
	a.sent = true
	c.Set("happy_first_response_at", time.Now())
}

// The caller is exclusively in the upstream round trip while the timer owns
// the downstream writer. Join it before any subsequent stream / error writes,
// including panic unwinding. Never invoke the timer while parsing a frame.
func (a *happyAck) duringHeaderWait(c *gin.Context) func() {
	if !a.pending() || !a.early {
		return func() {}
	}
	wait := time.Until(a.deadline)
	if wait <= 0 {
		a.emit(c, true)
		return func() {}
	}
	done := make(chan struct{})
	timer := time.AfterFunc(wait, func() {
		defer close(done)
		a.emit(c, true)
	})
	return func() {
		if !timer.Stop() {
			<-done
		}
	}
}

func (s *OpenAIGatewayService) doHappyUpstream(c *gin.Context, req *http.Request, proxy string, account *Account) (*http.Response, error) {
	ack := happyFor(c, account)
	if ack.pending() && ack.early {
		// Do not dispatch if an immediate notification already failed.
		if !ack.deadline.After(time.Now()) {
			ack.emit(c, true)
			if ack.writeErr != nil {
				return nil, ack.writeErr
			}
		} else {
			defer ack.duringHeaderWait(c)()
		}
	}
	return s.doOpenAIUpstream(req, proxy, account)
}

// Only after a real SSE response. The main stream goroutine owns this timer.
// An upstream arriving after the deadline gets one immediate notification.
func (a *happyAck) streamTimer(c *gin.Context, resp *http.Response) *openAIEarlyStream {
	timer := &openAIEarlyStream{}
	if a == nil || c == nil || c.Request == nil || resp == nil {
		return timer
	}
	timer.ctx = c.Request.Context()
	if !a.pending() || resp.StatusCode != http.StatusOK ||
		!strings.EqualFold(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]), "text/event-stream") {
		return timer
	}
	if d := time.Until(a.deadline); d <= 0 {
		a.emit(c, false)
	} else {
		timer.timer = time.NewTimer(d)
		timer.ch = timer.timer.C
	}
	return timer
}

func (a *happyAck) observe(c *gin.Context, data []byte, typ string) {
	if a == nil {
		return
	}
	if bytes.Contains(data, []byte(`"usage"`)) {
		if u, ok := extractOpenAIUsageFromJSONBytes(data); (ok && openAIUsageHasTokens(&u)) || gjson.GetBytes(data, "usage.total_tokens").Int() > 0 || gjson.GetBytes(data, "response.usage.total_tokens").Int() > 0 {
			a.irreversible = true
		}
	}
	switch typ {
	case "response.output_text.delta":
		if gjson.GetBytes(data, "delta").String() != "" {
			if _, ok := c.Get("happy_first_text_at"); !ok {
				c.Set("happy_first_text_at", time.Now())
			}
			a.irreversible = true
		}
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		if gjson.GetBytes(data, "delta").String() != "" {
			a.irreversible = true
		}
	}
}

func (a *happyAck) output() {
	if a != nil {
		a.stop = true
		a.irreversible = true
	}
}
