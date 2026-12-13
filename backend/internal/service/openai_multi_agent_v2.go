package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	multiAgentNamespace  = "collaboration"
	multiAgentAlias      = "collaboration-optimize"
	multiAgentActiveKey  = "openai_multi_agent_v2_active"
	multiAgentSessionKey = "openai_multi_agent_v2_session"
)

// prepareOpenAIMultiAgentV2 applies the three CPA protocol adaptations without
// a User-Agent gate: downstream routers can replace the original Codex UA.
// Conversion of encrypted_content is a field conversion, NOT decryption.
// Only native OpenAI Responses traffic calls this function.
func prepareOpenAIMultiAgentV2(c *gin.Context, account *Account, body []byte, ws bool) ([]byte, error) {
	if !ws && c != nil {
		c.Set(multiAgentActiveKey, false)
		c.Set(multiAgentSessionKey, false)
	}
	// OAuth keeps King-native namespaces and encrypted envelopes. Do not apply
	// the East API-key adapter to a subsequent OAuth failover using the same context.
	if account == nil || !account.IsOpenAIApiKey() {
		return body, nil
	}
	event := gjson.GetBytes(body, "type").String()
	inherited := false
	if ws && !openAIWSFrameHasExplicitToolDeclarations(body) && event != "session.update" {
		// Native response.create continuations may omit tools. Keep the prior
		// turn's mapping unless a session declaration explicitly supersedes it.
		inherited = multiAgentContextBool(c, multiAgentActiveKey)
		if c != nil {
			if v, ok := c.Get(multiAgentSessionKey); ok {
				if session, hasDeclaration := v.(bool); hasDeclaration {
					inherited = session
				}
			}
		}
	}
	out, renamed, err := transformOpenAIMultiAgentV2(body, inherited)
	if err != nil {
		return body, err
	}
	if c != nil {
		if ws && event == "session.update" {
			if gjson.GetBytes(body, "session.tools").Exists() {
				c.Set(multiAgentSessionKey, renamed)
			}
		} else {
			c.Set(multiAgentActiveKey, renamed)
		}
	}
	return out, nil
}

func multiAgentContextBool(c *gin.Context, key string) bool {
	if c == nil {
		return false
	}
	v, _ := c.Get(key)
	b, _ := v.(bool)
	return b
}

// Raw JSON edits preserve number precision, ordering and untouched opaque data.
func transformOpenAIMultiAgentV2Legacy(body []byte, inherited bool) ([]byte, bool, error) {
	if !json.Valid(body) {
		return body, inherited, nil
	}
	if !inherited && !bytes.Contains(body, []byte("agent_message")) &&
		!bytes.Contains(body, []byte("spawn_agent")) && !bytes.Contains(body, []byte("send_message")) &&
		!bytes.Contains(body, []byte("followup_task")) {
		return body, false, nil
	}
	out := body
	var editErr error
	set := func(path string, value any) {
		if editErr == nil {
			out, editErr = sjson.SetBytes(out, path, value)
		}
	}
	del := func(path string) {
		if editErr == nil {
			out, editErr = sjson.DeleteBytes(out, path)
		}
	}
	type toolRef struct {
		path, parent string
		tool         gjson.Result
	}
	var refs []toolRef
	var visitTools func(string, string)
	visitTools = func(path, parent string) {
		gjson.GetBytes(body, path).ForEach(func(i, tool gjson.Result) bool {
			p := path + "." + i.String()
			refs = append(refs, toolRef{p, parent, tool})
			if tool.Get("type").String() == "namespace" {
				visitTools(p+".tools", p)
			}
			return true
		})
	}
	roots := []string{"", "response.", "session."}
	var inputPaths []string
	for _, root := range roots {
		if gjson.GetBytes(body, root+"tools").IsArray() {
			visitTools(root+"tools", "")
		}
		input := gjson.GetBytes(body, root+"input")
		if input.IsArray() {
			input.ForEach(func(i, item gjson.Result) bool {
				p := root + "input." + i.String()
				inputPaths = append(inputPaths, p)
				if item.Get("type").String() == "additional_tools" {
					visitTools(p+".tools", "")
				}
				return true
			})
		} else if input.IsObject() {
			inputPaths = append(inputPaths, root+"input")
		}
	}
	conflict := false
	namespaces := map[string]bool{}
	for _, ref := range refs {
		name := ref.tool.Get("name").String()
		if name == multiAgentAlias || strings.HasPrefix(name, multiAgentAlias+".") || strings.HasPrefix(name, multiAgentAlias+"__") ||
			strings.HasPrefix(name, multiAgentNamespace+"__") || strings.HasPrefix(name, multiAgentNamespace+".") {
			// Do not hide a pre-existing flattened-name collision or restore
			// an alias onto a distinct client-declared flat function.
			conflict = true
		}
		if ref.tool.Get("type").String() != "function" {
			continue
		}
		switch name {
		case "spawn_agent", "send_message", "followup_task":
			if ref.tool.Get("parameters.properties.message.encrypted").Exists() {
				del(ref.path + ".parameters.properties.message.encrypted")
			}
		}
		if name == "spawn_agent" && ref.parent != "" && gjson.GetBytes(body, ref.parent+".name").String() == multiAgentNamespace {
			namespaces[ref.parent] = true
		}
	}
	renamed := !conflict && (len(namespaces) > 0 || inherited)
	if renamed {
		for p := range namespaces {
			set(p+".name", multiAgentAlias)
		}
	}
	for _, p := range inputPaths {
		item := gjson.GetBytes(body, p)
		if item.Get("type").String() == "agent_message" && item.Get("content").IsArray() {
			item.Get("content").ForEach(func(i, part gjson.Result) bool {
				if part.Get("type").String() == "encrypted_content" && part.Get("encrypted_content").Type == gjson.String {
					partPath := p + ".content." + i.String()
					set(partPath+".type", "input_text")
					set(partPath+".text", part.Get("encrypted_content").String())
					del(partPath + ".encrypted_content")
				}
				return true
			})
		}
		if renamed && (item.Get("type").String() == "function_call" || item.Get("type").String() == "custom_tool_call") {
			if item.Get("namespace").String() == multiAgentNamespace {
				set(p+".namespace", multiAgentAlias)
			}
			for _, sep := range []string{".", "__"} {
				if name := item.Get("name").String(); strings.HasPrefix(name, multiAgentNamespace+sep) {
					set(p+".name", multiAgentAlias+strings.TrimPrefix(name, multiAgentNamespace))
				}
			}
		}
	}
	if renamed {
		for _, root := range roots {
			if gjson.GetBytes(body, root+"tool_choice.type").String() == "namespace" && gjson.GetBytes(body, root+"tool_choice.name").String() == multiAgentNamespace {
				set(root+"tool_choice.name", multiAgentAlias)
			}
			if gjson.GetBytes(body, root+"tool_choice.namespace").String() == multiAgentNamespace {
				set(root+"tool_choice.namespace", multiAgentAlias)
			}
		}
	}
	if editErr != nil {
		return body, false, editErr
	}
	return out, renamed, nil
}

// All HTTP JSON/SSE and WS response writers already share the Codex name
// restoration hook; restore here after any existing namespace flattening.
func restoreOpenAIMultiAgentV2(c *gin.Context, payload []byte) []byte {
	key := multiAgentActiveKey
	switch gjson.GetBytes(payload, "type").String() {
	case "session.created", "session.updated":
		key = multiAgentSessionKey
	}
	if !multiAgentContextBool(c, key) || !bytes.Contains(payload, []byte(multiAgentAlias)) || !json.Valid(payload) {
		return payload
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || !restoreMultiAgentValue(value) {
		return payload
	}
	out, err := json.Marshal(value)
	if err != nil {
		return payload
	}
	return out
}

func restoreMultiAgentValue(value any) bool {
	changed := false
	switch v := value.(type) {
	case []any:
		for _, child := range v {
			if restoreMultiAgentValue(child) {
				changed = true
			}
		}
	case map[string]any:
		typ, _ := v["type"].(string)
		call := typ == "function_call" || typ == "custom_tool_call"
		if call && v["namespace"] == multiAgentAlias {
			v["namespace"] = multiAgentNamespace
			changed = true
		}
		if name, ok := v["name"].(string); ok {
			switch {
			case typ == "namespace" && name == multiAgentAlias:
				v["name"] = multiAgentNamespace
				changed = true
			case call && strings.HasPrefix(name, multiAgentAlias+"."):
				v["name"] = strings.TrimPrefix(name, multiAgentAlias+".")
				v["namespace"] = multiAgentNamespace
				changed = true
			case call && strings.HasPrefix(name, multiAgentAlias+"__"):
				v["name"] = multiAgentNamespace + strings.TrimPrefix(name, multiAgentAlias)
				changed = true
			}
		}
		for k, child := range v {
			// Opaque arguments, user content and tool outputs are never traversed.
			if k == "arguments" || k == "input" || k == "content" || k == "parameters" || k == "metadata" ||
				(k == "output" && (typ == "function_call_output" || typ == "custom_tool_call_output")) {
				continue
			}
			if restoreMultiAgentValue(child) {
				changed = true
			}
		}
	}
	return changed
}
