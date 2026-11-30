package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type activeOpenAIStreamKey struct{}

// StartOpenAIActiveStream starts BEFORE account selection and the upstream HTTP
// round trip. An outbound-only gateway acknowledgement never enters the usage /
// upstream TTFT parser. It is not generated model text or a tool invocation.
// Responses uses a namespaced extension event (ignored by tolerant SDKs), preceded
// by a provisional empty response.created for SDK accumulators. The real upstream
// response ID, output indices, history and completed object remain untouched.
func (s *OpenAIGatewayService) StartOpenAIActiveStream(c *gin.Context, start time.Time, model string, chat bool) func() {
	if c == nil || c.Request == nil || c.Writer == nil {
		return func() {}
	}
	e := s.newEarlyStream(c.Request.Context(), start)
	if !e.enabled() {
		return func() {}
	}
	original := c.Writer
	w := &openAIActiveStreamWriter{ResponseWriter: original, header: original.Header().Clone(), ctx: c.Request.Context(), early: e, model: model, chat: chat, id: "resp_gateway_" + strings.ReplaceAll(uuid.NewString(), "-", ""), status: http.StatusOK, size: -1, stop: make(chan struct{}), done: make(chan struct{})}
	if chat {
		w.id = "chatcmpl-gateway-" + strings.TrimPrefix(w.id, "resp_gateway_")
	}
	c.Writer = w
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), activeOpenAIStreamKey{}, true))
	go func() {
		defer close(w.done)
		select {
		case <-w.stop:
		case <-w.ctx.Done():
		case <-e.ch:
			w.mu.Lock()
			if !w.closed && !w.released && w.ctx.Err() == nil {
				w.ackLocked()
			}
			w.mu.Unlock()
		}
	}()
	return func() {
		w.mu.Lock()
		w.closed = true
		w.stopLocked()
		if w.pending.Len() > 0 && w.ctx.Err() == nil {
			_, _ = w.writeLocked(w.pending.Bytes())
			w.pending.Reset()
			original.Flush()
		}
		w.mu.Unlock()
		<-w.done // no timer may retain a pooled gin writer after this request
		if c.Writer == w {
			c.Writer = original
		}
	}
}

// The request goroutine owns header. The timer never accesses it; it uses only
// the already-copied middleware headers on the underlying writer. All underlying
// writer operations are serialized. Logical size excludes the acknowledgement so
// an upstream retry remains possible until genuine upstream output is published.
type openAIActiveStreamWriter struct {
	gin.ResponseWriter
	mu                                            sync.Mutex
	header                                        http.Header
	ctx                                           context.Context
	early                                         *openAIEarlyStream
	model, id                                     string
	chat, acknowledged, released, closed, stopped bool
	status, size                                  int
	pending                                       bytes.Buffer
	stop, done                                    chan struct{}
}

func (w *openAIActiveStreamWriter) Header() http.Header { return w.header }
func (w *openAIActiveStreamWriter) Status() int         { w.mu.Lock(); defer w.mu.Unlock(); return w.status }
func (w *openAIActiveStreamWriter) Size() int           { w.mu.Lock(); defer w.mu.Unlock(); return w.size }
func (w *openAIActiveStreamWriter) Written() bool       { return w.Size() >= 0 }
func (w *openAIActiveStreamWriter) stopLocked() {
	if !w.stopped {
		w.stopped = true
		w.early.close()
		close(w.stop)
	}
}
func (w *openAIActiveStreamWriter) copyHeadersLocked() {
	if w.ResponseWriter.Written() {
		return
	}
	h := w.ResponseWriter.Header()
	for k := range h {
		delete(h, k)
	}
	for k, v := range w.header {
		h[k] = append([]string(nil), v...)
	}
}
func (w *openAIActiveStreamWriter) WriteHeader(code int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size < 0 && code > 0 {
		w.status = code
	}
}
func (w *openAIActiveStreamWriter) WriteHeaderNow() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status != http.StatusOK && !w.acknowledged {
		w.stopLocked()
		w.copyHeadersLocked()
		w.ResponseWriter.WriteHeader(w.status)
		w.ResponseWriter.WriteHeaderNow()
		w.size = 0
	}
}
func (w *openAIActiveStreamWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.released || w.acknowledged {
		w.ResponseWriter.Flush()
	}
}
func (w *openAIActiveStreamWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *openAIActiveStreamWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.ctx.Err() != nil {
		return 0, context.Canceled
	}
	if w.size < 0 {
		w.size = 0
	}
	w.size += len(p)
	// Final local / exhausted-upstream JSON errors retain their HTTP status before
	// the deadline; after the SSE acknowledgement they become terminal SSE errors.
	if w.status >= 400 || strings.Contains(w.header.Get("Content-Type"), "application/json") {
		w.stopLocked()
		w.released = true
		if w.acknowledged {
			w.pending.Reset()
			var envelope map[string]json.RawMessage
			if json.Unmarshal(p, &envelope) != nil || envelope["error"] == nil {
				return 0, fmt.Errorf("invalid JSON error after gateway acknowledgement")
			}
			var event []byte
			if w.chat {
				event = append(append([]byte("data: "), p...), []byte("\n\ndata: [DONE]\n\n")...)
			} else {
				event = []byte(fmt.Sprintf("event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":%q,\"object\":\"response\",\"status\":\"failed\",\"output\":[],\"error\":%s}}\n\n", w.id, envelope["error"]))
			}
			_, err := w.ResponseWriter.Write(event)
			w.ResponseWriter.Flush()
			return len(p), err
		}
		w.copyHeadersLocked()
		w.ResponseWriter.WriteHeader(w.status)
		return w.ResponseWriter.Write(p)
	}
	if w.released && !w.chat && w.pending.Len() == 0 {
		_, err := w.writeLocked(p)
		return len(p), err
	}
	w.pending.Write(p)
	// Do not split an SSE frame when the timer wins between data and blank line.
	for {
		b := w.pending.Bytes()
		end := bytes.Index(b, []byte("\n\n"))
		delim := 2
		if end < 0 {
			end = bytes.Index(b, []byte("\r\n\r\n"))
			delim = 4
		}
		if end < 0 {
			break
		}
		frame := append([]byte(nil), b[:end+delim]...)
		if !w.released && !activeStreamFrameUrgent(frame, w.chat) {
			break
		}
		if !w.released {
			w.released = true
			w.stopLocked()
		}
		w.pending.Next(end + delim)
		if _, err := w.writeLocked(frame); err != nil {
			return len(p), err
		}
	}
	// Metadata may precede content within one Write, so inspect the whole pending
	// batch, then release it atomically as soon as genuine content/terminal arrives.
	if !w.released && (activeStreamFrameUrgent(w.pending.Bytes(), w.chat) || w.pending.Len() > 1<<20) {
		w.released = true
		w.stopLocked()
		_, err := w.writeLocked(w.pending.Bytes())
		w.pending.Reset()
		return len(p), err
	}
	return len(p), nil
}

func activeStreamFrameUrgent(b []byte, chat bool) bool {
	for _, line := range bytes.Split(b, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		data := strings.TrimSpace(string(line[5:]))
		if data == "[DONE]" || !gjson.Valid(data) {
			return true
		}
		if !chat {
			if openAIStreamDataStartsClientOutput(data, gjson.Get(data, "type").String()) || openAIStreamEventTypeIsTerminal(gjson.Get(data, "type").String()) {
				return true
			}
			continue
		}
		if gjson.Get(data, "error").Exists() || gjson.Get(data, "usage").IsObject() {
			return true
		}
		for _, choice := range gjson.Get(data, "choices").Array() {
			if choice.Get("finish_reason").String() != "" {
				return true
			}
			for k, v := range choice.Get("delta").Map() {
				if k != "role" && v.Raw != "null" && v.String() != "" {
					return true
				}
			}
		}
	}
	return false
}

func (w *openAIActiveStreamWriter) ackLocked() {
	w.acknowledged = true
	w.released = true
	h := w.ResponseWriter.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.ResponseWriter.WriteHeader(http.StatusOK)
	var prefix string
	if w.chat {
		prefix = fmt.Sprintf("data: {\"id\":%q,\"object\":\"chat.completion.chunk\",\"created\":%d,\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"\"},\"finish_reason\":null}]}\n\n", w.id, time.Now().Unix(), w.model)
	} else {
		prefix = fmt.Sprintf("event: response.created\ndata: {\"type\":\"response.created\",\"sequence_number\":0,\"response\":{\"id\":%q,\"object\":\"response\",\"created_at\":%d,\"model\":%q,\"status\":\"in_progress\",\"output\":[],\"metadata\":{\"sub2api_gateway_ack\":\"true\"}}}\n\nevent: sub2api.gateway_ready\ndata: {\"type\":\"sub2api.gateway_ready\",\"source\":\"gateway\",\"model_output\":false}\n\n", w.id, time.Now().Unix(), w.model)
	}
	_, _ = w.ResponseWriter.Write([]byte(prefix))
	w.ResponseWriter.Flush()
	// Pending real frames remain unchanged except a Chat chunk's opaque stream ID.
	if w.pending.Len() > 0 && (bytes.HasSuffix(w.pending.Bytes(), []byte("\n\n")) || bytes.HasSuffix(w.pending.Bytes(), []byte("\r\n\r\n"))) {
		_, _ = w.writeLocked(w.pending.Bytes())
		w.pending.Reset()
		w.ResponseWriter.Flush()
	}
}

func (w *openAIActiveStreamWriter) writeLocked(b []byte) (int, error) {
	if !w.acknowledged {
		w.copyHeadersLocked()
		w.ResponseWriter.WriteHeader(w.status)
	}
	if w.chat && w.acknowledged {
		lines := bytes.Split(b, []byte("\n"))
		for i, line := range lines {
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			data := bytes.TrimSpace(line[5:])
			if gjson.GetBytes(data, "object").String() == "chat.completion.chunk" {
				if changed, err := sjson.SetBytes(data, "id", w.id); err == nil {
					lines[i] = append([]byte("data: "), changed...)
				}
			}
		}
		_, err := w.ResponseWriter.Write(bytes.Join(lines, []byte("\n")))
		return len(b), err
	}
	return w.ResponseWriter.Write(b)
}
