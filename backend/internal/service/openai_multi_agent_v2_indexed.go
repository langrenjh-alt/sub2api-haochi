package service

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// transformOpenAIMultiAgentV2 keeps references into one immutable request snapshot.
// In particular, input[i] is never looked up again from the beginning of input.
// Edits are made to small, disjoint objects and the full body is assembled once.
// Unusual shapes or ambiguous spans retain the original implementation.
func transformOpenAIMultiAgentV2(body []byte, inherited bool) ([]byte, bool, error) {
	if !json.Valid(body) {
		return body, inherited, nil
	}
	if !inherited && !bytes.Contains(body, []byte("agent_message")) &&
		!bytes.Contains(body, []byte("spawn_agent")) && !bytes.Contains(body, []byte("send_message")) &&
		!bytes.Contains(body, []byte("followup_task")) {
		return body, false, nil
	}
	doc := gjson.ParseBytes(body)
	if !doc.IsObject() {
		return transformOpenAIMultiAgentV2Legacy(body, inherited)
	}
	type toolRef struct{ tool, parent gjson.Result }
	var tools []toolRef
	var inputs []gjson.Result
	var choices []gjson.Result
	compatible := true
	var visit func(gjson.Result, gjson.Result)
	visit = func(array, parent gjson.Result) {
		if !array.Exists() {
			return
		}
		if !array.IsArray() {
			compatible = false
			return
		}
		array.ForEach(func(_, tool gjson.Result) bool {
			tools = append(tools, toolRef{tool, parent})
			if tool.Get("type").String() == "namespace" {
				visit(tool.Get("tools"), tool)
			}
			return compatible
		})
	}
	for _, root := range []gjson.Result{doc, doc.Get("response"), doc.Get("session")} {
		if array := root.Get("tools"); array.IsArray() {
			visit(array, gjson.Result{})
		}
		input := root.Get("input")
		if input.IsArray() {
			input.ForEach(func(_, item gjson.Result) bool {
				inputs = append(inputs, item)
				if item.Get("type").String() == "additional_tools" {
					visit(item.Get("tools"), gjson.Result{})
				}
				return compatible
			})
		} else if input.IsObject() {
			inputs = append(inputs, input)
		}
		choices = append(choices, root.Get("tool_choice"))
	}
	var edits []openAIResponsesToolSchemaEdit
	patch := func(original gjson.Result, replacement []byte, err error) {
		start, end := original.Index, original.Index+len(original.Raw)
		if err != nil || !original.Exists() || start < 0 || end > len(body) ||
			!bytes.Equal(body[start:end], []byte(original.Raw)) {
			compatible = false
			return
		}
		edits = append(edits, openAIResponsesToolSchemaEdit{start: start, end: end, replacement: string(replacement)})
	}
	setString := func(original gjson.Result, value string) {
		// Use the existing encoder, including its escaping rules, not json.Marshal.
		encoded, err := sjson.SetBytes([]byte(`{"v":null}`), "v", value)
		patch(original, []byte(gjson.GetBytes(encoded, "v").Raw), err)
	}
	namespaces := map[int]gjson.Result{}
	conflict := false
	for _, ref := range tools {
		name := ref.tool.Get("name").String()
		if name == multiAgentAlias || strings.HasPrefix(name, multiAgentAlias+".") || strings.HasPrefix(name, multiAgentAlias+"__") ||
			strings.HasPrefix(name, multiAgentNamespace+"__") || strings.HasPrefix(name, multiAgentNamespace+".") {
			conflict = true
		}
		if ref.tool.Get("type").String() != "function" {
			continue
		}
		switch name {
		case "spawn_agent", "send_message", "followup_task":
			message := ref.tool.Get("parameters.properties.message")
			if message.Get("encrypted").Exists() {
				if !message.IsObject() {
					compatible = false
				} else {
					replacement, err := sjson.DeleteBytes([]byte(message.Raw), "encrypted")
					patch(message, replacement, err)
				}
			}
		}
		if name == "spawn_agent" && ref.parent.Exists() && ref.parent.Get("name").String() == multiAgentNamespace {
			namespaces[ref.parent.Index] = ref.parent
		}
	}
	renamed := !conflict && (len(namespaces) > 0 || inherited)
	if renamed {
		for _, namespace := range namespaces {
			setString(namespace.Get("name"), multiAgentAlias)
		}
	}
	for _, item := range inputs {
		typ := item.Get("type").String()
		if typ == "agent_message" {
			if content := item.Get("content"); content.IsArray() {
				content.ForEach(func(_, part gjson.Result) bool {
					if part.Get("type").String() == "encrypted_content" && part.Get("encrypted_content").Type == gjson.String {
						replacement, err := sjson.SetBytes([]byte(part.Raw), "type", "input_text")
						if err == nil {
							replacement, err = sjson.SetBytes(replacement, "text", part.Get("encrypted_content").String())
						}
						if err == nil {
							replacement, err = sjson.DeleteBytes(replacement, "encrypted_content")
						}
						patch(part, replacement, err)
					}
					return compatible
				})
			}
		}
		if renamed && (typ == "function_call" || typ == "custom_tool_call") {
			if namespace := item.Get("namespace"); namespace.String() == multiAgentNamespace {
				setString(namespace, multiAgentAlias)
			}
			name := item.Get("name")
			for _, sep := range []string{".", "__"} {
				if strings.HasPrefix(name.String(), multiAgentNamespace+sep) {
					setString(name, multiAgentAlias+strings.TrimPrefix(name.String(), multiAgentNamespace))
				}
			}
		}
	}
	if renamed {
		for _, choice := range choices {
			if choice.Get("type").String() == "namespace" && choice.Get("name").String() == multiAgentNamespace {
				setString(choice.Get("name"), multiAgentAlias)
			}
			if namespace := choice.Get("namespace"); namespace.String() == multiAgentNamespace {
				setString(namespace, multiAgentAlias)
			}
		}
	}
	if !compatible {
		return transformOpenAIMultiAgentV2Legacy(body, inherited)
	}
	if len(edits) == 0 {
		return body, renamed, nil
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	for i := 1; i < len(edits); i++ {
		if edits[i].start < edits[i-1].end {
			return transformOpenAIMultiAgentV2Legacy(body, inherited)
		}
	}
	out, _, err := applyOpenAIResponsesToolSchemaEdits(body, edits)
	if err != nil {
		return transformOpenAIMultiAgentV2Legacy(body, inherited)
	}
	return out, renamed, nil
}
