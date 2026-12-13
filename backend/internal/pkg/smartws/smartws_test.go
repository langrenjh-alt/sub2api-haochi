package smartws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func localPool(t *testing.T, handler http.HandlerFunc) (*Pool, string) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := defaultPoolConfig()
	c.allowed = func(u *url.URL) bool { return strings.HasPrefix(u.String(), server.URL) }
	c.dialer = &websocket.Dialer{HandshakeTimeout: time.Second}
	c.handshake = time.Second
	c.dialConcurrent = 32
	c.dialBurst = 128
	c.dialRate = 128
	c.wait = 0
	p := newPool(c)
	t.Cleanup(p.Close)
	return p, server.URL + "/backend-api/codex/responses"
}
func poolRequest(t *testing.T, target, session string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewBufferString(`{"model":"fixture","stream":true,"input":[{"role":"user","content":"完整输入 <tool>& 文本"}],"tools":[{"type":"function","name":"fixture","parameters":{"type":"object"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fixture-token")
	req.Header.Set("Chatgpt-Account-Id", "fixture-account")
	req.Header.Set("Session_id", session)
	return req
}
func emitReply(conn *websocket.Conn, id string) error {
	for _, event := range []string{
		fmt.Sprintf(`{"type":"response.created","response":{"id":%q,"status":"in_progress"}}`, id),
		fmt.Sprintf(`{"type":"response.output_text.delta","response_id":%q,"delta":"ok"}`, id),
		fmt.Sprintf(`{"type":"response.completed","response":{"id":%q,"status":"completed","usage":{"input_tokens":7,"output_tokens":2}}}`, id),
	} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
			return err
		}
	}
	return nil
}
func TestSmartWSSameSessionReusePreservesCompleteBody(t *testing.T) {
	var connections, turns atomic.Int32
	p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		connections.Add(1)
		for {
			_, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			var message map[string]json.RawMessage
			if json.Unmarshal(data, &message) != nil || string(message["type"]) != `"response.create"` || len(message["tools"]) == 0 || !bytes.Contains(data, []byte("完整输入 <tool>& 文本")) {
				t.Error("message changed or incomplete")
				return
			}
			if _, exists := message["stream"]; exists {
				t.Error("HTTP stream field leaked")
				return
			}
			if emitReply(c, fmt.Sprintf("response-%d", turns.Add(1))) != nil {
				return
			}
		}
	})
	for i := 0; i < 2; i++ {
		resp, handled, err := p.Try(poolRequest(t, target, "same-session"), "", "group:1/user:1/key:1")
		if err != nil || !handled || resp == nil {
			t.Fatalf("handled=%v err=%v", handled, err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !bytes.Contains(data, []byte("response.completed")) {
			t.Fatalf("stream=%s err=%v", data, err)
		}
	}
	if connections.Load() != 1 || turns.Load() != 2 || p.Stats()["reused"] != uint64(1) {
		t.Fatalf("connections=%d turns=%d stats=%v", connections.Load(), turns.Load(), p.Stats())
	}
	t.Log("requests=2; upstream_connections=1; complete_input_tools_preserved=true; terminal_release=true")
}
func TestSmartWSIdentityIsolation(t *testing.T) {
	var count atomic.Int32
	p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) {
		c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer c.Close()
		count.Add(1)
		for {
			if _, _, e = c.ReadMessage(); e != nil {
				return
			}
			if emitReply(c, fmt.Sprintf("isolation-%d", time.Now().UnixNano())) != nil {
				return
			}
		}
	})
	for _, scope := range []string{"group:1/user:1/key:1", "group:1/user:2/key:2"} {
		resp, h, e := p.Try(poolRequest(t, target, "same-client-session"), "", scope)
		if e != nil || !h {
			t.Fatalf("%v %v", h, e)
		}
		_, e = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	if count.Load() != 2 {
		t.Fatalf("cross-identity reuse: %d connections", count.Load())
	}
}
func TestSmartWSCapacityFallsBackBeforeDispatch(t *testing.T) {
	release := make(chan struct{})
	var turns atomic.Int32
	p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) {
		c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer c.Close()
		if _, _, e = c.ReadMessage(); e == nil {
			turns.Add(1)
			<-release
		}
	})
	defer close(release)
	p.config.perKey = 1
	p.config.perAccount = 1
	p.config.capacity = 1
	p.config.hardCapacity = 1
	first, h, e := p.Try(poolRequest(t, target, "busy"), "", "scope")
	if e != nil || !h {
		t.Fatalf("%v %v", h, e)
	}
	defer first.Body.Close()
	resp, h, e := p.Try(poolRequest(t, target, "busy"), "", "scope")
	if e != nil || h || resp != nil {
		t.Fatalf("capacity must fall back before sending: %v %v", h, e)
	}
}
func TestSmartWSHandshakeFallbackAndError(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusTooManyRequests, http.StatusUnauthorized} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":"fixture"}`))
			})
			resp, h, e := p.Try(poolRequest(t, target, "handshake"), "", "scope")
			if e != nil {
				t.Fatal(e)
			}
			if status == 404 {
				if h || resp != nil {
					t.Fatal("unsupported handshake must use original transport")
				}
			} else {
				if !h || resp == nil || resp.StatusCode != status {
					t.Fatalf("status not preserved: %v %v", resp, h)
				}
				resp.Body.Close()
			}
		})
	}
}
func TestSmartWSTransportErrorCarriesOutputBoundary(t *testing.T) {
	for _, output := range []bool{false, true} {
		t.Run(fmt.Sprint(output), func(t *testing.T) {
			p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) {
				c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if e != nil {
					return
				}
				defer c.Close()
				if _, _, e = c.ReadMessage(); e != nil {
					return
				}
				_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.created","response":{"id":"boundary","status":"in_progress"}}`))
				if output {
					_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.output_text.delta","response_id":"boundary","delta":"x"}`))
				}
			})
			resp, h, e := p.Try(poolRequest(t, target, "boundary"), "", "scope")
			if e != nil || !h {
				t.Fatalf("%v %v", h, e)
			}
			_, e = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			var sent *SentError
			if !errors.As(e, &sent) || !sent.TransportFailure || sent.BeforeOutput == output {
				t.Fatalf("output=%v err=%#v", output, e)
			}
		})
	}
}
func TestSmartWSCancelledRequestDoesNotDispatch(t *testing.T) {
	p, target := localPool(t, func(w http.ResponseWriter, r *http.Request) { t.Error("cancelled request reached server") })
	req := poolRequest(t, target, "cancel")
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	_, h, e := p.Try(req.WithContext(ctx), "", "scope")
	if !h || !errors.Is(e, context.Canceled) {
		t.Fatalf("%v %v", h, e)
	}
}
func TestSmartWSPayloadEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       bool
	}{
		{"full", `{"stream":true,"model":"fixture","input":[],"tools":[]}`, true},
		{"nonstream", `{"stream":false}`, false}, {"background", `{"stream":true,"background":true}`, false},
		{"continuation", `{"stream":true,"previous_response_id":"prior"}`, false}, {"conversation", `{"stream":true,"conversation":"prior"}`, false},
		{"duplicate", `{"stream":true,"stream":true}`, false}, {"nested_duplicate", `{"stream":true,"input":{"x":1,"x":2}}`, false},
		{"trailing", `{"stream":true} {}`, false}, {"explicit_null", `{"stream":true,"previous_response_id":null}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := prepareMessage([]byte(tc.body))
			if ok != tc.want {
				t.Fatalf("eligible=%v want=%v", ok, tc.want)
			}
		})
	}
}
