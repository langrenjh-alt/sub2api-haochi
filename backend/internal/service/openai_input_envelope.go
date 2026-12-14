package service

import (
	"bytes"

	"github.com/tidwall/gjson"
)

// Only for transformations that never inspect or edit input. Keep the
// conversation in the caller's immutable buffer, not in every intermediate
// JSON document. Never pass the projection to forwarding or policy checks.
const openAILargeBodyMin = 64 << 10

type openAIInputEnvelope struct {
	meta  []byte
	input []byte
}

func splitOpenAIInput(body []byte) openAIInputEnvelope {
	const maxMeta = 256 << 10
	if len(body) < openAILargeBodyMin {
		return openAIInputEnvelope{meta: body}
	}
	root := parseRawJSONView(body)
	if !root.IsObject() {
		return openAIInputEnvelope{meta: body}
	}
	input := root.Get("input")
	start, size := input.Index, len(input.Raw)
	if start <= 0 || size < len(body)/2 || len(body)-size > maxMeta || start > len(body)-size || (!input.IsArray() && input.Type != gjson.String) {
		return openAIInputEnvelope{meta: body}
	}
	meta := make([]byte, 0, len(body)-size+4)
	meta = append(meta, body[:start]...)
	meta = append(meta, "null"...)
	meta = append(meta, body[start+size:]...)
	return openAIInputEnvelope{meta: meta, input: body[start : start+size]}
}

// Locate the original slot again: deletions can shift its byte offset.
// Fall back to the ordinary code path if a future edit touches the slot.
func (e openAIInputEnvelope) restore(meta []byte) ([]byte, bool) {
	if e.input == nil {
		return meta, true
	}
	idx := parseRawJSONView(meta).Get("input").Index
	if idx <= 0 || idx > len(meta)-4 || !bytes.Equal(meta[idx:idx+4], []byte("null")) {
		return nil, false
	}
	out := make([]byte, 0, len(meta)-4+len(e.input))
	out = append(out, meta[:idx]...)
	out = append(out, e.input...)
	out = append(out, meta[idx+4:]...)
	return out, true
}
