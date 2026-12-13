package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const multiAgentFixture = `{"model":"gpt-5.1","instructions":"Test only","tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"spawn_agent","parameters":{"type":"object","properties":{"message":{"type":"string","encrypted":true},"model":{"type":"string"}}}},{"type":"function","name":"send_message","parameters":{"properties":{"message":{"type":"string","encrypted":true}}}},{"type":"function","name":"followup_task","parameters":{"properties":{"message":{"type":"string","encrypted":false}}}},{"type":"function","name":"wait","parameters":{"properties":{"message":{"encrypted":true}}}}]}],"input":[{"role":"user","content":"Keep original text"},{"type":"agent_message","id":"amsg_test","author":"/root/a","recipient":"/root","content":[{"type":"encrypted_content","encrypted_content":"plaintext task"},{"type":"encrypted_content","encrypted_content":"gAAAA_opaque_test_only"},{"type":"input_text","text":"keep"}]},{"type":"reasoning","encrypted_content":"reasoning-kept","summary":[]},{"type":"compaction","encrypted_content":"compaction-kept"},{"type":"function_call","namespace":"collaboration","name":"send_message","call_id":"call_1","arguments":"{\"message\":\"collaboration-optimize\"}"},{"type":"function_call_output","call_id":"call_1","output":"collaboration-optimize"}],"large":9007199254740993}`
const multiAgentOutput = `{"id":"resp_multi","object":"response","status":"completed","model":"gpt-5.1","output":[{"type":"function_call","namespace":"collaboration-optimize","name":"spawn_agent","call_id":"call_new","arguments":"{\"message\":\"literal collaboration-optimize\"}"}],"usage":{"input_tokens":1,"output_tokens":1}}`

func assertMultiAgentRequest(t *testing.T, body []byte) {
	t.Helper()
	require.Equal(t, multiAgentAlias, gjson.GetBytes(body, "tools.0.name").String())
	for i := 0; i < 3; i++ {
		require.False(t, gjson.GetBytes(body, "tools.0.tools."+string(rune('0'+i))+".parameters.properties.message.encrypted").Exists())
	}
	require.True(t, gjson.GetBytes(body, "tools.0.tools.3.parameters.properties.message.encrypted").Bool())
	require.Equal(t, "plaintext task", gjson.GetBytes(body, "input.1.content.0.text").String())
	require.Equal(t, "gAAAA_opaque_test_only", gjson.GetBytes(body, "input.1.content.1.text").String(), "field conversion must not claim decryption")
	require.False(t, gjson.GetBytes(body, "input.1.content.1.encrypted_content").Exists())
	require.Equal(t, "/root/a", gjson.GetBytes(body, "input.1.author").String())
	require.Equal(t, "reasoning-kept", gjson.GetBytes(body, "input.2.encrypted_content").String())
	require.Equal(t, "compaction-kept", gjson.GetBytes(body, "input.3.encrypted_content").String())
	require.Equal(t, multiAgentAlias, gjson.GetBytes(body, "input.4.namespace").String())
	require.Equal(t, gjson.Get(multiAgentFixture, "input.4.arguments").String(), gjson.GetBytes(body, "input.4.arguments").String())
	require.Equal(t, "9007199254740993", gjson.GetBytes(body, "large").Raw)
}

func TestMultiAgentV2Transform(t *testing.T) {
	body, renamed, err := transformOpenAIMultiAgentV2([]byte(multiAgentFixture), false)
	require.NoError(t, err)
	require.True(t, renamed)
	assertMultiAgentRequest(t, body)
	for _, input := range []string{`{"model":"gpt-5.1","input":"hello"}`, `{"input":[{"type":"reasoning","encrypted_content":"keep"}]}`, `not-json`} {
		out, active, err := transformOpenAIMultiAgentV2([]byte(input), false)
		require.NoError(t, err)
		require.False(t, active)
		require.Equal(t, input, string(out))
	}
}

func TestMultiAgentV2LiteConflictAndShape(t *testing.T) {
	for _, root := range []string{"tools", "input.0.tools", "session.tools", "response.tools"} {
		b := []byte(`{"input":[{"type":"additional_tools"}]}`)
		b, _ = sjson.SetRawBytes(b, root, []byte(gjson.Get(multiAgentFixture, "tools").Raw))
		out, active, err := transformOpenAIMultiAgentV2(b, false)
		require.NoError(t, err)
		require.True(t, active)
		require.Equal(t, multiAgentAlias, gjson.GetBytes(out, root+".0.name").String())
	}
	b, _ := sjson.SetBytes([]byte(multiAgentFixture), "tools.1", map[string]any{"type": "namespace", "name": multiAgentAlias, "tools": []any{}})
	out, active, err := transformOpenAIMultiAgentV2(b, false)
	require.NoError(t, err)
	require.False(t, active)
	require.Equal(t, "collaboration", gjson.GetBytes(out, "tools.0.name").String())
	require.Equal(t, "plaintext task", gjson.GetBytes(out, "input.1.content.0.text").String())
	require.False(t, gjson.GetBytes(out, "tools.0.tools.0.parameters.properties.message.encrypted").Exists())
	input := `{"input":{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":12},{"type":"encrypted_content","encrypted_content":""}]}}`
	out, _, err = transformOpenAIMultiAgentV2([]byte(input), false)
	require.NoError(t, err)
	require.Equal(t, "encrypted_content", gjson.GetBytes(out, "input.content.0.type").String())
	require.Equal(t, "input_text", gjson.GetBytes(out, "input.content.1.type").String())
}

func TestMultiAgentV2RestoreAndState(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	a := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	_, err := prepareOpenAIMultiAgentV2(c, a, []byte(multiAgentFixture), false)
	require.NoError(t, err)
	for _, payload := range []string{multiAgentOutput, `{"type":"response.output_item.added","item":` + gjson.Get(multiAgentOutput, "output.0").Raw + `}`, `{"type":"response.completed","response":` + multiAgentOutput + `}`} {
		out := restoreCodexToolNamesFromContext(c, []byte(payload))
		require.NotContains(t, string(out), `"namespace":"collaboration-optimize"`)
		require.Contains(t, string(out), `"namespace":"collaboration"`)
		require.Contains(t, string(out), "literal collaboration-optimize")
	}
	for _, name := range []string{"collaboration-optimize.spawn_agent", "collaboration-optimize__spawn_agent"} {
		out := restoreCodexToolNamesFromContext(c, []byte(`{"type":"custom_tool_call","name":"`+name+`","input":{"type":"namespace","name":"collaboration-optimize"}}`))
		require.Equal(t, multiAgentAlias, gjson.GetBytes(out, "input.name").String())
		require.NotEqual(t, name, gjson.GetBytes(out, "name").String())
	}
	// session.update must not rewrite the still-streaming previous turn's map.
	_, err = prepareOpenAIMultiAgentV2(c, a, []byte(`{"type":"session.update","session":{"tools":[]}}`), true)
	require.NoError(t, err)
	require.Contains(t, string(restoreCodexToolNamesFromContext(c, []byte(multiAgentOutput))), `"namespace":"collaboration"`)
	_, err = prepareOpenAIMultiAgentV2(c, a, []byte(`{"type":"response.create","input":[]}`), true)
	require.NoError(t, err)
	require.Equal(t, multiAgentOutput, string(restoreCodexToolNamesFromContext(c, []byte(multiAgentOutput))))
	// An HTTP failover into another platform cannot inherit OpenAI state.
	_, err = prepareOpenAIMultiAgentV2(c, &Account{Platform: PlatformGrok}, []byte(multiAgentFixture), false)
	require.NoError(t, err)
	require.False(t, multiAgentContextBool(c, multiAgentActiveKey))
}

func TestMultiAgentV2HTTPForward(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		for _, stream := range []bool{false, true} {
			for _, oauth := range []bool{false, true} {
				t.Run(strings.Join([]string{map[bool]string{false: "normal", true: "passthrough"}[passthrough], map[bool]string{false: "json", true: "sse"}[stream], map[bool]string{false: "key", true: "oauth"}[oauth]}, "/"), func(t *testing.T) {
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
					c.Request.Header.Set("User-Agent", "FrostFoxRouter/0.1")
					upstreamOutput := multiAgentOutput
					if oauth {
						upstreamOutput = strings.Replace(upstreamOutput, "collaboration-optimize", "collaboration", 1)
					}
					response := upstreamOutput
					ct := "application/json"
					if stream || oauth {
						ct = "text/event-stream"
						response = "data: {\"type\":\"response.completed\",\"response\":" + upstreamOutput + "}\n\ndata: [DONE]\n\n"
					}
					up := &httpUpstreamSequenceRecorder{responses: []*http.Response{{StatusCode: 200, Header: http.Header{"Content-Type": []string{ct}}, Body: io.NopCloser(strings.NewReader(response))}}}
					cfg := &config.Config{}
					cfg.Security.URLAllowlist.Enabled = false
					svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: up, toolCorrector: NewCodexToolCorrector()}
					a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "test", "access_token": "test"}, Extra: map[string]any{"openai_responses_mode": "force_responses"}}
					if oauth {
						a.Type = AccountTypeOAuth
					}
					if passthrough {
						a.Extra["openai_passthrough"] = true
						a.Extra["openai_oauth_passthrough"] = true
					}
					b, _ := sjson.SetBytes([]byte(multiAgentFixture), "stream", stream)
					_, err := svc.Forward(context.Background(), c, a, b)
					require.NoError(t, err)
					require.Len(t, up.bodies, 1)
					if oauth {
						require.Equal(t, "collaboration", gjson.GetBytes(up.bodies[0], "tools.0.name").String())
						require.Equal(t, "collaboration", gjson.GetBytes(up.bodies[0], "input.4.namespace").String())
						require.Equal(t, "collaboration-optimize", gjson.GetBytes(up.bodies[0], "input.5.output").String())
					} else {
						assertMultiAgentRequest(t, up.bodies[0])
					}
					require.Contains(t, rec.Body.String(), `"namespace":"collaboration"`)
					require.NotContains(t, rec.Body.String(), `"namespace":"collaboration-optimize"`)
				})
			}
		}
	}
}

func TestMultiAgentV2WSForward(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
	cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	conn := &openAIWSCaptureConn{events: [][]byte{[]byte(`{"type":"response.completed","response":` + multiAgentOutput + `}`)}}
	pool := newOpenAIWSConnPool(cfg)
	pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: conn})
	defer pool.Close()
	svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: &httpUpstreamRecorder{}, cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg), toolCorrector: NewCodexToolCorrector(), openaiWSPool: pool}
	a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "test"}, Extra: map[string]any{"responses_websockets_v2_enabled": true, "openai_responses_mode": "force_responses"}}
	_, err := svc.Forward(context.Background(), c, a, []byte(multiAgentFixture))
	require.NoError(t, err)
	require.NotEmpty(t, conn.writes)
	raw, _ := json.Marshal(conn.writes[len(conn.writes)-1])
	assertMultiAgentRequest(t, raw)
}

func TestMultiAgentV2WSPassthroughTurns(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(context.Canceled)
	up := newStagedPassthroughConn()
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 10
	server, done := startPassthroughLifecycleServer(t, ctx, newPassthroughLifecycleService(cfg, up), passthroughLifecycleAccount())
	defer server.Close()
	body, _ := sjson.SetBytes([]byte(multiAgentFixture), "type", "response.create")
	client := dialPassthroughLifecycleClientWithPayload(t, server, string(body))
	defer client.CloseNow()
	for turn := 0; turn < 3; turn++ {
		if turn > 0 {
			follow := body
			if turn == 2 {
				follow, _ = sjson.DeleteBytes(body, "tools")
			}
			writeCtx, stop := context.WithTimeout(ctx, 3*time.Second)
			require.NoError(t, client.Write(writeCtx, coderws.MessageText, follow))
			stop()
		}
		request := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
		if turn < 2 {
			assertMultiAgentRequest(t, request)
		} else {
			require.Equal(t, multiAgentAlias, gjson.GetBytes(request, "input.4.namespace").String())
			require.Equal(t, "plaintext task", gjson.GetBytes(request, "input.1.content.0.text").String())
		}
		up.Send(`{"type":"response.completed","response":` + multiAgentOutput + `}`)
		response, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
		require.NoError(t, err)
		require.Equal(t, multiAgentNamespace, gjson.GetBytes(response, "response.output.0.namespace").String())
	}
	require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not close")
	}
}
