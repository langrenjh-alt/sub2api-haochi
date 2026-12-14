package service

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// Put metadata AFTER conversation history. A benchmark with model first and a
// tiny input systematically hides repeated full-document misses.
func eastResponsesFixture(size int, sampling bool) []byte {
	var body bytes.Buffer
	_, _ = body.WriteString(`{"input":[`)
	for i := 0; i < size; i += 64 << 10 {
		if i > 0 {
			_ = body.WriteByte(',')
		}
		_, _ = fmt.Fprintf(&body, `{"role":"user","content":[{"type":"input_text","text":"%s"}]}`, strings.Repeat("a", min(64<<10, size-i)))
	}
	_, _ = body.WriteString(`],"model":"gpt-6.3-astra","stream":true,"reasoning":{"effort":"high","context":"all_turns"},"parallel_tool_calls":false,"tools":[{"type":"function","name":"find"}]`)
	if sampling {
		_, _ = body.WriteString(`,"temperature":0.7,"top_p":1,"logprobs":true,"top_logprobs":3,"include":["message.output_text.logprobs","reasoning.encrypted_content","message.output_text.logprobs"]`)
	}
	_ = body.WriteByte('}')
	return body.Bytes()
}

func BenchmarkEastTTFT(b *testing.B) {
	const model = "gpt-6.3-astra"
	for _, size := range []int{256 << 10, 5 << 20} {
		body := eastResponsesFixture(size, false)
		sampled := eastResponsesFixture(size, true)
		req, err := getOpenAIRequestBodyMap(nil, body)
		if err != nil {
			b.Fatal(err)
		}
		items, ok := req["input"].([]any)
		if !ok {
			b.Fatal("expected fixture input array")
		}
		for _, op := range []string{"Clean", "Sampling", "Decode", "Lite", "Guard", "Compact", "Combined"} {
			b.Run(fmt.Sprintf("%s/%dKiB", op, size>>10), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					var err error
					switch op {
					case "Clean":
						_, err = normalizeGPT63ResponsesRequest(body, model)
					case "Sampling":
						_, err = normalizeGPT63ResponsesRequest(sampled, model)
					case "Decode":
						_, err = getOpenAIRequestBodyMap(nil, body)
					case "Lite":
						_, _, err = normalizeOpenAIResponsesLiteToolsPayload(body)
					case "Compact":
						_, _, err = normalizeOpenAICompactRequestBody(body)
					case "Guard":
						if inputContainsText(items, openAICompatClaudeCodeTodoGuardMarker) {
							b.Fatal("unexpected marker")
						}
					case "Combined":
						out, e := normalizeGPT63ResponsesRequest(sampled, model)
						if e != nil {
							b.Fatal(e)
						}
						out, _, e = normalizeOpenAIResponsesReasoningMode(out, model)
						if e != nil {
							b.Fatal(e)
						}
						out, _, e = normalizeOpenAIResponsesLiteToolsPayload(out)
						if e != nil {
							b.Fatal(e)
						}
						decoded, e := getOpenAIRequestBodyMap(nil, out)
						if e != nil {
							b.Fatal(e)
						}
						history, ok := decoded["input"].([]any)
						if !ok {
							b.Fatal("expected normalized input array")
						}
						if inputContainsText(history, openAICompatClaudeCodeTodoGuardMarker) {
							b.Fatal("unexpected marker")
						}
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
