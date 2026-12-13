package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"strconv"
	"strings"
	"time"
)

// A receipt names the exact input that produced a reply, not a new permission
// or a native RPC capability. The scheduler must still authorize the account.
func GeminiToolRouteKeys(apiKeyID int64, model string, b []byte) (current, parent string, refill bool) {
	if len(b) > 32<<20 || apiKeyID <= 0 {
		return
	}
	var req toolWire
	if json.Unmarshal(b, &req) != nil {
		return
	}
	return toolRouteDigest(apiKeyID, model, &req, len(b))
}

type toolMsg struct {
	Role  string
	Parts []json.RawMessage
}
type toolWire struct {
	Contents []toolMsg
	Tools    []json.RawMessage
	System   json.RawMessage `json:"systemInstruction"`
	Alt      json.RawMessage `json:"system_instruction"`
}

// The messages adapter has its own namespace; preserve each whole block for
// hashing, including invocation IDs and result payloads.
func MessagesToolRouteKeys(apiKeyID int64, model string, b []byte) (string, string, bool) {
	if len(b) > 32<<20 || apiKeyID <= 0 {
		return "", "", false
	}
	var a struct {
		System   json.RawMessage
		Tools    []json.RawMessage
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
	}
	if json.Unmarshal(b, &a) != nil || len(a.Tools) == 0 {
		return "", "", false
	}
	w := toolWire{Tools: a.Tools, System: a.System}
	for _, m := range a.Messages {
		role := m.Role
		if role == "assistant" {
			role = "model"
		}
		v := bytes.TrimSpace(m.Content)
		if len(v) == 0 {
			return "", "", false
		}
		msg := toolMsg{Role: role}
		if v[0] == '[' {
			if json.Unmarshal(v, &msg.Parts) != nil {
				return "", "", false
			}
		} else {
			msg.Parts = []json.RawMessage{v}
		}
		w.Contents = append(w.Contents, msg)
	}
	return toolRouteDigest(apiKeyID, "messages:"+model, &w, len(b))
}
func toolRouteDigest(apiKeyID int64, model string, req *toolWire, size int) (current, parent string, refill bool) {
	if len(req.Contents) == 0 || len(req.Tools) == 0 {
		return
	}
	last := -1
	hasResult, hasCall := false, false
	for i := len(req.Contents) - 1; i >= 0; i-- {
		c := req.Contents[i]
		if c.Role == "model" {
			last = i
			for _, p := range c.Parts {
				if routePart(p, "functionCall", "function_call", strings.HasPrefix(model, "messages:")) {
					hasCall = true
					break
				}
			}
			break
		}
		if c.Role != "" && c.Role != "user" {
			break
		}
		for _, p := range c.Parts {
			if routePart(p, "functionResponse", "function_response", strings.HasPrefix(model, "messages:")) {
				hasResult = true
				break
			}
		}
	}
	refill = hasResult && hasCall && last > 0
	// Keep memory bounded for media-heavy requests. Still use ordinary sticky
	// ownership for an identified refill; never alter the forwarded bytes.
	if size > 4<<20 {
		return
	}
	h := sha256.New()
	write := func(raw []byte) bool {
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&v) != nil {
			return false
		}
		x, err := json.Marshal(v)
		if err != nil {
			return false
		}
		h.Write(x)
		h.Write([]byte{0})
		return true
	}
	h.Write([]byte(strconv.FormatInt(apiKeyID, 10) + "\x00" + model + "\x00"))
	sys := req.System
	if len(sys) == 0 {
		sys = req.Alt
	}
	if len(sys) > 0 && !write(sys) {
		return
	}
	for _, x := range req.Tools {
		if !write(x) {
			return
		}
	}
	h.Write([]byte{0xff})
	key := func(h hash.Hash) string { return "gemini-tool-parent:v1:" + hex.EncodeToString(h.Sum(nil)) }
	for i, c := range req.Contents {
		if refill && i == last {
			parent = key(h)
		}
		role := c.Role
		if role == "" {
			role = "user"
		}
		h.Write([]byte(role))
		h.Write([]byte{0})
		for _, p := range c.Parts {
			if !write(p) {
				return "", "", refill
			}
		}
		h.Write([]byte{0xfe})
	}
	return key(h), parent, refill
}
func routePart(b json.RawMessage, k, alt string, msg bool) bool {
	var p map[string]json.RawMessage
	if json.Unmarshal(b, &p) != nil {
		return false
	}
	if msg {
		return (k == "functionCall" && string(p["type"]) == `"tool_use"`) || (k == "functionResponse" && string(p["type"]) == `"tool_result"`)
	}
	for _, n := range []string{k, alt} {
		if v := bytes.TrimSpace(p[n]); len(v) > 1 && v[0] == '{' {
			return true
		}
	}
	return false
}
func GeminiToolRouteEnabled(groups string, groupID int64, model string) bool {
	if !strings.HasPrefix(strings.ToLower(model), "gemini-4-") || groupID <= 0 {
		return false
	}
	id := strconv.FormatInt(groupID, 10)
	for _, v := range strings.Split(groups, ",") {
		if strings.TrimSpace(v) == id {
			return true
		}
	}
	return false
}

// Empty by default; releases may opt in specific group IDs. Does not change
// account membership, concurrency, model checks, quota or billing.
var GeminiToolRouteGroups string

func (s *GatewayService) RememberGeminiToolParent(ctx context.Context, group *int64, key string, account int64) error {
	if c, ok := s.cache.(interface {
		RecordToolRoute(context.Context, int64, string, int64, time.Duration) error
	}); ok && key != "" && account > 0 {
		return c.RecordToolRoute(ctx, derefGroupID(group), key, account, 15*time.Minute)
	}
	return nil
}
