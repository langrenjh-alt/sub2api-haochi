package service

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"sort"

	"github.com/tidwall/gjson"
)

// Hash the entire business envelope, and each result in the transcript.
// Key order and transport metadata are not semantic; values, including tool
// output, remain byte-exact. Don't unmarshal numbers into float64.
func bindChainFields(h hash.Hash, obj gjson.Result, mode string) bool {
	if !obj.IsObject() {
		return false
	}
	fields := make(map[string]string)
	valid := true
	obj.ForEach(func(k, v gjson.Result) bool {
		key := k.String()
		if _, dup := fields[key]; dup || len(fields) >= 96 || len(key) > 128 {
			valid = false
			return false
		}
		fields[key] = v.Raw
		return true
	})
	if !valid {
		return false
	}
	names := make([]string, 0, len(fields))
	for k := range fields {
		if mode != "result" {
			switch k {
			case "event_id", "request_id", "client_request_id", "trace_id":
				continue
			case "type":
				if obj.Get(k).String() != "response.create" {
					return false
				}
				continue
			case "response":
				if mode != "wrapper" {
					return false
				}
				continue
			case "input", "stream", "stream_options":
				if mode == "wrapper" {
					return false
				}
				continue
			}
			if mode == "wrapper" {
				return false
			}
		}
		names = append(names, k)
	}
	sort.Strings(names)
	fmt.Fprintf(h, "%s:%d:", mode, len(names))
	for _, k := range names {
		fmt.Fprintf(h, "%d:%s:%d:", len(k), k, len(fields[k]))
		io.WriteString(h, fields[k])
	}
	return true
}

// Only an intact refused transcript repeated with zero to four appended
// tool results qualifies. On write, remember ONLY the entire refused request,
// never its ancestors. No history or tool output goes to a model or store.
func mixedToolChain(envelope, root gjson.Result, wrapped bool) []string {
	if wrapped && !bindChainFields(sha256.New(), envelope, "wrapper") {
		return nil
	}
	h := sha256.New()
	if !bindChainFields(h, root, "request") {
		return nil
	}
	var recent [5]string
	seen := make(map[string]bool)
	n, items := 0, 0
	valid, history := true, false
	root.Get("input").ForEach(func(_, v gjson.Result) bool {
		items++
		if items > 4096 || !v.IsObject() {
			valid = false
			return false
		}
		switch v.Get("type").String() {
		case "function_call_output", "custom_tool_call_output", "computer_call_output":
			call, out := v.Get("call_id"), v.Get("output")
			if v.Get("role").Exists() || v.Get("content").Exists() || call.Type != gjson.String ||
				!strongToolCallID.MatchString(call.Str) || seen[call.Str] || !out.Exists() || out.Type == gjson.Null ||
				!bindChainFields(h, v, "result") {
				valid = false
				return false
			}
			seen[call.Str] = true
			if history {
				recent[n%len(recent)] = hex.EncodeToString(h.Sum(nil))
				n++
			}
		default:
			history = true
			n = 0
			fmt.Fprintf(h, "item:%d:", len(v.Raw))
			io.WriteString(h, v.Raw)
		}
		return true
	})
	if !valid || n == 0 {
		return nil
	}
	digests := make([]string, min(n, len(recent)))
	for i := range digests {
		digests[i] = recent[(n-i-1)%len(recent)]
	}
	return digests
}
