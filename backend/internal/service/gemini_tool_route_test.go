package service

import "testing"

func TestToolRouteExactParent(t *testing.T) {
	root := []byte(`{"tools":[{"functionDeclarations":[{"name":"lookup"}]}],"contents":[{"parts":[{"text":"question"}]}]}`)
	next := []byte(`{"contents":[{"role":"user","parts":[{"text":"question"}]},{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{}},"thoughtSignature":"fixture"}]},{"role":"user","parts":[{"functionResponse":{"name":"lookup","response":{"ok":true}}}]},{"role":"user","parts":[{"text":"continue"}]}],"tools":[{"functionDeclarations":[{"name":"lookup"}]}]}`)
	first, _, r := GeminiToolRouteKeys(7, "gemini-4-neon", root)
	cur, parent, r2 := GeminiToolRouteKeys(7, "gemini-4-neon", next)
	if r || !r2 || parent == "" || first != parent || cur == first {
		t.Fatal("wrong prior input")
	}
	other, _, _ := GeminiToolRouteKeys(8, "gemini-4-neon", root)
	if first == other {
		t.Fatal("key collision")
	}
	other, _, _ = GeminiToolRouteKeys(7, "gemini-4-carbon", root)
	if first == other {
		t.Fatal("model collision")
	}
	if !GeminiToolRouteEnabled("58,140", 140, "gemini-4-neon") || GeminiToolRouteEnabled("58,140", 14, "gemini-4-neon") {
		t.Fatal("rollout scope")
	}
}

func TestToolRouteMessages(t *testing.T) {
	a := []byte(`{"tools":[{"name":"look"}],"messages":[{"role":"user","content":"Go"}]}`)
	b := []byte(`{"tools":[{"name":"look"}],"messages":[{"role":"user","content":"Go"},{"role":"assistant","content":[{"type":"tool_use","name":"look","id":"z"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"z","content":"ok"}]}]}`)
	first, _, r := MessagesToolRouteKeys(1, "m", a)
	_, parent, rr := MessagesToolRouteKeys(1, "m", b)
	if r || !rr || first == "" || first != parent {
		t.Fatal("lost messages owner")
	}
}
