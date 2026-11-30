package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func jsonoptMultiCompare(t *testing.T, b []byte, inherited bool) {
	t.Helper()
	saved := append([]byte(nil), b...)
	old, oc, oe := transformOpenAIMultiAgentV2Legacy(b, inherited)
	got, gc, ge := transformOpenAIMultiAgentV2(b, inherited)
	if oc != gc || fmt.Sprint(oe) != fmt.Sprint(ge) || !bytes.Equal(old, got) {
		t.Fatalf("inherited=%v input=%q old=(%q,%v,%v) got=(%q,%v,%v)", inherited, b, old, oc, oe, got, gc, ge)
	}
	if !bytes.Equal(saved, b) {
		t.Fatal("input mutated")
	}
}
func TestJSONOptMultiDifferential(t *testing.T) {
	seeds := []string{multiAgentFixture, `{}`, `not-json`, `[]`,
		` { "input" : [{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"x","text":"old"}]}]} `,
		`{"tools":[{"type":"namespace","name":"collaboration","tools":{"odd.name":{"type":"function","name":"spawn_agent"}}}]}`,
		`{"input":[{"type":"function_call","namespace":"collaboration","name":"collaboration.a<&\\\""}]}`,
		`{"tools":[{"type":"namespace","name":"collaboration","name":"other","tools":[{"type":"function","name":"spawn_agent","parameters":{"properties":{"message":{"encrypted":null,"encrypted":true}}}}]}]}`,
	}
	for _, s := range seeds {
		for _, v := range []bool{false, true} {
			jsonoptMultiCompare(t, []byte(s), v)
		}
	}
	r := rand.New(rand.NewSource(20261125))
	for n := 0; n < 1200; n++ {
		var input []any
		for i := 0; i < r.Intn(35)+1; i++ {
			switch r.Intn(4) {
			case 0:
				input = append(input, map[string]any{"type": "agent_message", "content": []any{map[string]any{"type": "encrypted_content", "encrypted_content": fmt.Sprintf("opaque_%d_<&>_🙂", i), "text": "old"}, map[string]any{"type": "input_text", "text": "keep"}}})
			case 1:
				input = append(input, map[string]any{"type": "function_call", "name": "collaboration.send_message", "namespace": "collaboration", "arguments": `{"opaque":"collaboration-optimize"}`})
			default:
				input = append(input, map[string]any{"type": "message", "content": strings.Repeat("unchanged ", r.Intn(100))})
			}
		}
		tool := map[string]any{"type": "namespace", "name": "collaboration", "tools": []any{map[string]any{"type": "function", "name": "spawn_agent", "parameters": map[string]any{"properties": map[string]any{"message": map[string]any{"type": "string", "encrypted": true}}}}}}
		tools := []any{tool}
		if n%4 == 0 {
			tools = append(tools, map[string]any{"type": "function", "name": "collaboration-optimize.x"})
		}
		var payload any = map[string]any{"tools": tools, "input": input, "tool_choice": map[string]any{"type": "namespace", "name": "collaboration", "namespace": "collaboration"}, "large": json.Number("9007199254740993")}
		if n%3 == 0 {
			payload = map[string]any{"session": payload}
		}
		if n%3 == 1 {
			payload = map[string]any{"response": payload}
		}
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if n%5 == 0 {
			var pretty bytes.Buffer
			json.Indent(&pretty, b, "", " ")
			b = pretty.Bytes()
		}
		jsonoptMultiCompare(t, b, n%2 == 0)
	}
	t.Log("1200 generated + collision/duplicate/opaque/WS-root fixtures; byte-identical to original")
}
func FuzzJSONOptMulti(f *testing.F) {
	f.Add([]byte(multiAgentFixture), false)
	f.Add([]byte(`{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"abc"}]}]}`), true)
	f.Fuzz(func(t *testing.T, b []byte, inherited bool) {
		if len(b) > 65536 {
			t.Skip()
		}
		jsonoptMultiCompare(t, b, inherited)
	})
}
