package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestEastLargeObjectMatchesStreamingUseNumber(t *testing.T) {
	prefix := `{"padding":"` + strings.Repeat("a", openAILargeBodyMin) + `",`
	for _, tail := range []string{
		`"n":900719925474099312345,"nested":[1e+1024,-0,1.0000,{"n":0.00001,"s":"1e309"}]}`,
		`"k":2,"k":null,"k":{"dup":1,"dup":123.45},"K":true,"data":[null,"\ud800"]}`,
		`"x":1,"x":"abc","x":[true,3],"abc":false,"\u0061bc":4}`,
		`"v":null} {}`, `"v":true} trailing`, `"v":1e`, `"v":"` + "\xff" + `"}`,
	} {
		body := []byte(prefix + tail)
		before := bytes.Clone(body)
		var got, want map[string]any
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		err := dec.Decode(&want)
		gotErr := decodeOpenAIJSONUseNumber(body, &got)
		if !json.Valid(body) {
			require.Error(t, gotErr, tail)
		} else {
			require.NoError(t, err)
			require.NoError(t, gotErr)
			require.Equal(t, want, got, tail)
		}
		require.True(t, bytes.Equal(body, before))
	}
	dest := map[string]any{"preserved": true}
	require.NoError(t, decodeOpenAIJSONUseNumber([]byte(prefix+`"n":7}`), &dest))
	require.Equal(t, true, dest["preserved"])
	require.Equal(t, json.Number("7"), dest["n"])
}

func TestEastEnvelopeSamplingWire(t *testing.T) {
	const model = "gpt-6.3-astra"
	history := strings.Repeat("x", 80<<10)
	for _, input := range []string{
		`[{"content":"` + history + `","temperature":0.8,"n":1.00e9,"text":"\\\"input\":null"}]`,
		`"\u4e2d\n` + history + `"`,
	} {
		for _, tmpl := range []string{
			`  { "temperature":1.0, "input" : %s, "include":["keep","message.output_text.logprobs","message.output_text.logprobs"],"top_p":0.9 } `,
			`{"in\u0070ut":%s,"input":[42],"top_p":0.2,"temperature":0.8,"temperature":1,"logprobs":false}`,
			`{"input":%s,"reasoning":{"effort":"high"},"metadata":{"top_p":1}}`,
			`{"top_logprobs":2,"logprobs":true,"input":%s}`,
		} {
			body := []byte(fmt.Sprintf(tmpl, input))
			require.True(t, json.Valid(body), tmpl)
			before := bytes.Clone(body)
			require.NotNil(t, splitOpenAIInput(body).input)
			want, changed, err := stripGPT6Sampling(body)
			require.NoError(t, err)
			got, err := normalizeGPT63ResponsesRequest(body, model)
			require.NoError(t, err)
			require.True(t, bytes.Equal(want, got), tmpl)
			require.True(t, bytes.Equal(body, before))
			if !changed {
				require.Same(t, &body[0], &got[0])
			}
		}
	}
	for _, bad := range []string{`"reasoning":{"effort":"none"}`, `"output_config":{"effort":"minimal"}`, `"reasoning_effort":"none"`, `"model":"gpt-6.3-astra-minimal"`} {
		body := []byte(`{"input":["` + history + `"],` + bad + `}`)
		got, err := normalizeGPT63ResponsesRequest(body, model)
		require.Error(t, err)
		require.Same(t, &body[0], &got[0])
	}
}

func TestEastCompactWire(t *testing.T) {
	for _, text := range []string{
		`{"tools":[],"input":[{"type":"message","n":1e+1000}],"stream":true,"model":"a","model":"b","parallel_tool_calls":false}`,
		`{"input":"hello","previous_response_id":null,"store":false,"text":{"name":"<foo>"},"reasoning":{"effort":"low"},"service_tier":"standard"}`,
		`{"model":"a","input":[{"type":"additional_tools","tools":[{}]}],"parallel_tool_calls":true}`,
		`{"in\u0070ut":["a","\u003c"],"instructions":"\n","tools":[{"name":"find"}],"parallel_tool_calls":true}`,
		`{"input":null,"prompt_cache_key":"omitted"}`, `[]`, `{}`, string(eastResponsesFixture(1<<20, true)),
	} {
		body := []byte(text)
		want := []byte("{}")
		for _, k := range []string{"model", "input", "instructions", "tools", "parallel_tool_calls", "reasoning", "service_tier", "text", "previous_response_id"} {
			if v := gjson.GetBytes(body, k); v.Exists() {
				var err error
				want, err = sjson.SetRawBytes(want, k, []byte(v.Raw))
				require.NoError(t, err)
			}
		}
		want, _, err := normalizeOpenAIParallelToolCallsWithoutTools(want, false)
		require.NoError(t, err)
		got, changed, err := normalizeOpenAICompactRequestBody(body)
		require.NoError(t, err)
		require.True(t, bytes.Equal(got, want))
		require.Equal(t, !bytes.Equal(body, want), changed)
	}
}

func TestEastLiteEnvelopeValidation(t *testing.T) {
	body := eastResponsesFixture(80<<10, false)
	got, changed, err := normalizeOpenAIResponsesLiteToolsPayload(body)
	require.NoError(t, err)
	require.False(t, changed)
	require.Same(t, &body[0], &got[0])
	for _, bad := range [][]byte{
		bytes.Replace(body, []byte(`"role":`), []byte(`"role":,`), 1),
		append(bytes.Clone(body), ' ', '{', '}'),
		bytes.Replace(body, []byte(`"function"`), []byte(`"not_a_tool"`), 1),
		bytes.Replace(body, []byte(`"parallel_tool_calls":false`), []byte(`"parallel_tool_calls":null`), 1),
	} {
		_, _, err := normalizeOpenAIResponsesLiteToolsPayload(bad)
		require.Error(t, err)
	}
	ns := bytes.Replace(body, []byte(`"function"`), []byte(`"namespace"`), 1)
	migrated, changed, err := normalizeOpenAIResponsesLiteToolsPayload(ns)
	require.NoError(t, err)
	require.True(t, changed)
	require.True(t, bytes.Contains(migrated, []byte("additional_tools")))
	require.True(t, bytes.Contains(migrated, bytes.Repeat([]byte("a"), 64<<10)))
	parallel := bytes.Replace(body, []byte("false"), []byte("true"), 1)
	fixed, changed, err := normalizeOpenAIResponsesLiteParallelToolCallsPayload(parallel)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, gjson.False, gjson.GetBytes(fixed, "parallel_tool_calls").Type)
}

func TestEastGuardMatchesWireSearch(t *testing.T) {
	for _, v := range []any{
		nil, json.Number("123"), true, []any{"abc", map[string]any{"content": openAICompatClaudeCodeTodoGuardMarker}},
		map[string]any{openAICompatClaudeCodeTodoGuardMarker: "x"}, json.RawMessage(`{"value":"plain"}`),
	} {
		encoded, err := json.Marshal(v)
		require.NoError(t, err)
		for _, needle := range []string{"plain", openAICompatClaudeCodeTodoGuardMarker} {
			require.Equal(t, bytes.Contains(encoded, []byte(needle)), inputContainsText([]any{v}, needle))
		}
	}
}
