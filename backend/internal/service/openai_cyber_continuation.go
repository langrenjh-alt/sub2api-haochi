package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// Correlate only pre-block Responses admissions. Neither a network origin nor
// the API key alone is evidence. Never taint a *request's* parent on refusal:
// a second child of that same healthy parent can be unrelated.
type continuationShape struct {
	kind           string
	parent         string
	replay         bool
	stable, detail string
	chain          []string
}

var strongToolCallID = regexp.MustCompile(`^(?:call|fc)_[a-zA-Z0-9_-]{12,256}$`)

func continuationDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func strictResponseID(id gjson.Result) string {
	if id.Type == gjson.String && len(id.Str) >= 17 && openAIResponseIDPattern.MatchString(id.Str) {
		return id.Str
	}
	return ""
}

func refusedResponseID(mark *CyberPolicyMark) string {
	if mark == nil || mark.Code != "cyber_policy" || !gjson.Valid(mark.Body) {
		return ""
	}
	event := gjson.Parse(mark.Body)
	if strings.EqualFold(event.Get("error.code").String(), "cyber_policy") {
		return strictResponseID(event.Get("response_id"))
	}
	if event.Get("type").String() == "response.failed" && strings.EqualFold(event.Get("response.error.code").String(), "cyber_policy") {
		return strictResponseID(event.Get("response.id"))
	}
	return ""
}

// Reject ambiguous envelopes for the additional check, not the request.
func singleContinuationFields(obj gjson.Result) bool {
	if !obj.IsObject() {
		return false
	}
	var mask uint
	ok := true
	obj.ForEach(func(k, v gjson.Result) bool {
		var bit uint
		switch k.String() {
		case "input":
			bit = 1
		case "previous_response_id":
			bit = 2
		case "response":
			bit = 4
		case "type":
			bit = 8
		case "messages", "contents":
			ok = false
			return false
		default:
			return true
		}
		ok = mask&bit == 0
		mask |= bit
		return ok
	})
	return ok
}

// Inspect structure only. Tool values and prior turns are not classifier input.
// A mixed transcript still needs an exact tool replay or a verified direct
// parent refusal. The ordinary digest covers the full original wire body.
func responseContinuation(body []byte) continuationShape {
	other := continuationShape{kind: "other"}
	if len(body) > maxReviewTextBytes {
		other.detail = "body_over_cap"
		return other
	}
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return other
	}
	other.detail = "ambiguous_envelope"
	root := gjson.ParseBytes(body)
	envelope := root
	wrapped := false
	if !singleContinuationFields(root) {
		return other
	}
	if typ := root.Get("type"); typ.Exists() && typ.String() != "response.create" {
		return other
	}
	if nested := root.Get("response"); nested.Exists() {
		if root.Get("type").String() != "response.create" || root.Get("input").Exists() || root.Get("previous_response_id").Exists() || !singleContinuationFields(nested) {
			return other
		}
		wrapped = true
		root = nested
	}
	parent := root.Get("previous_response_id")
	sh := continuationShape{kind: "other", parent: strictResponseID(parent)}
	if parent.Exists() && sh.parent == "" {
		other.detail = "invalid_parent"
		return other
	}
	input := root.Get("input")
	if input.Exists() && !input.IsArray() {
		sh.detail = "scalar_input"
		return sh
	}
	var count, tools int
	lastTool, image := false, false
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool {
			count++
			image, lastTool = false, false
			typ := item.Get("type").String()
			switch typ {
			case "function_call_output", "custom_tool_call_output", "computer_call_output":
				id, out := item.Get("call_id"), item.Get("output")
				if !item.Get("role").Exists() && !item.Get("content").Exists() && id.Type == gjson.String && strongToolCallID.MatchString(id.Str) && out.Exists() && out.Type != gjson.Null {
					tools++
					lastTool = true
				}
			case "input_image":
				image = true
			case "message", "":
				if item.Get("role").String() == "user" {
					img := item.Get("content")
					if img.IsArray() {
						img.ForEach(func(_, v gjson.Result) bool { image = v.Get("type").String() == "input_image"; return !image })
					}
				}
			}
			return true
		})
	}
	switch {
	case count == 0:
		sh.kind = "empty"
		if sh.parent != "" {
			sh.kind = "previous_only"
		}
	case lastTool:
		sh.kind = "tool_output"
		if count != tools {
			sh.kind = "tool_with_context"
			sh.chain = mixedToolChain(envelope, root, wrapped)
			// No weaker fingerprint for nested envelopes carrying extra data.
			if !wrapped {
				sh.stable = mixedToolDigest(root)
			}
		}
		sh.replay = true
	case image:
		sh.kind = "image_only"
	default:
		sh.detail = "unrecognized_tail"
		if count > 0 {
			last, _ := lastJSONArrayElement(input)
			switch last.Get("type").String() {
			case "function_call_output", "custom_tool_call_output", "computer_call_output":
				sh.detail = "unbound_output"
			case "reasoning", "function_call", "computer_call", "custom_tool_call":
				sh.detail = "non_user_item"
			case "message", "":
				sh.detail = "message_boundary"
			}
		}
	}
	return sh
}

func (a *cyberAdmission) matchesKey(key *APIKey) bool {
	if a == nil || key == nil || a.protocol != ContentModerationProtocolOpenAIResponses || key.GroupID == nil || key.ID != a.key || *key.GroupID != a.group {
		return false
	}
	uid := key.UserID
	if key.User != nil {
		if uid != 0 && uid != key.User.ID {
			return false
		}
		uid = key.User.ID
	}
	return uid == a.user && uid > 0 && a.key > 0 && a.group > 0
}

func (a *cyberAdmission) continuationKey(kind, id string) string {
	return continuationDigest([]byte(fmt.Sprintf("cyber-continuation:v1|%d|%d|%d|%s|%s", a.user, a.key, a.group, kind, id)))
}

func (a *cyberAdmission) continuationKeys(sh continuationShape, deniedID string, lookup bool) []string {
	var keys []string
	if lookup {
		if sh.parent != "" && (sh.kind == "previous_only" || sh.kind == "tool_output" || sh.kind == "tool_with_context") {
			keys = append(keys, a.continuationKey("response", sh.parent))
		}
	} else if deniedID != "" && deniedID != sh.parent {
		keys = append(keys, a.continuationKey("response", deniedID))
	}
	if sh.replay && a.stage == "no_user_text" && a.digest != "" {
		keys = append(keys, a.continuationKey("tool", a.digest))
		if sh.stable != "" {
			keys = append(keys, a.continuationKey("mixed", sh.stable))
		}
		for _, digest := range sh.chain {
			keys = append(keys, a.continuationKey("chain", digest))
			if !lookup {
				break
			}
		}
	}
	return keys
}

// Expose only fixed reason labels to Ops; never log the fingerprint.
const (
	CyberContinuationResponse = "refused_response"
	CyberContinuationReplay   = "tool_replay"
	CyberContinuationMixed    = "mixed_tool_replay"
	CyberContinuationChain    = "tool_chain"
)

func (s *OpenAIGatewayService) FindBlockedCyberContinuation(ctx context.Context, trace *CyberReviewTrace, key *APIKey, body []byte) string {
	if trace == nil || s == nil {
		return ""
	}
	a := trace.current.Load()
	if !a.matchesKey(key) || a.stage != "no_user_text" || len(body) > maxReviewTextBytes || a.digest != continuationDigest(body) {
		return ""
	}
	sh := responseContinuation(body)
	keys := a.continuationKeys(sh, "", true)
	if len(keys) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if ok, _ := s.CyberSessionBlockRuntime(ctx); !ok {
		return ""
	}
	store := s.cyberSessionBlockStore()
	if store == nil {
		return ""
	}
	hit, err := store.FindCyberSessionBlocked(ctx, keys)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	for _, candidate := range keys {
		if hit == candidate {
			if candidate == a.continuationKey("tool", a.digest) {
				return CyberContinuationReplay
			}
			if sh.stable != "" && candidate == a.continuationKey("mixed", sh.stable) {
				return CyberContinuationMixed
			}
			for _, d := range sh.chain {
				if candidate == a.continuationKey("chain", d) {
					return CyberContinuationChain
				}
			}
			return CyberContinuationResponse
		}
	}
	return ""
}

// Keep only a digest, never parsed tool contents. Only delivery fields may
// vary across retries. All semantic fields (including the entire raw input,
// history, tool result, model and instructions) must still be identical.
// Duplicate/oversized top-level keys opt out, not into a looser comparison.
func mixedToolDigest(root gjson.Result) string {
	fields := make(map[string]string)
	seen := make(map[string]bool)
	valid := true
	root.ForEach(func(k, v gjson.Result) bool {
		name := k.String()
		if len(seen) >= 96 || len(name) > 128 || seen[name] {
			valid = false
			return false
		}
		seen[name] = true
		switch name {
		case "stream", "stream_options", "event_id", "client_request_id", "request_id", "trace_id":
			return true
		}
		fields[name] = v.Raw
		return true
	})
	if !valid || fields["input"] == "" {
		return ""
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		raw := fields[name]
		fmt.Fprintf(h, "%d:%s:%d:", len(name), name, len(raw))
		io.WriteString(h, raw)
	}
	return hex.EncodeToString(h.Sum(nil))
}
