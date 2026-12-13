//go:build unit

package service

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"strings"
	"testing"
)

const settlementFixture = `{"status":"aggregate","round_id":"round_fixture123","part":3,"duration_ms":24958}`

func TestACPUsageSettlementValidation(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, strings.Replace(settlementFixture, "aggregate", "weird", 1), strings.Replace(settlementFixture, "24958", "0", 1), strings.Replace(settlementFixture, "round_fixture123", "private/session", 1), strings.Replace(settlementFixture, `"part":3`, `"part":1`, 1)} {
		require.Nil(t, ParseUsageSettlement([]byte(raw)), raw)
	}
	for _, path := range []string{"usageMetadata", "usage", "response.usage", "message.usage"} {
		body := `{"acp2api_usage_settlement":` + settlementFixture + `}`
		parts := strings.Split(path, ".")
		for i := len(parts) - 1; i >= 0; i-- {
			body = `{"` + parts[i] + `":` + body + `}`
		}
		require.NotNil(t, extractUsageSettlement([]byte(body)))
	}
	v, ok := openAIUsageFromGJSON(gjson.Parse(`{"prompt_tokens":49840,"completion_tokens":4903,"acp2api_usage_settlement":` + settlementFixture + `}`))
	require.True(t, ok)
	require.Equal(t, int64(24958), v.UsageSettlement.DurationMS)
	for _, path := range []string{"usage", "message.usage"} {
		_ = path
	}
	claude := parseClaudeUsageFromResponseBody([]byte(`{"usage":{"input_tokens":9679,"output_tokens":4903,"acp2api_usage_settlement":` + settlementFixture + `}}`))
	require.NotNil(t, claude.UsageSettlement)
	for _, passthrough := range []bool{false, true} {
		u := &ClaudeUsage{}
		data := `{"type":"message_delta","usage":{"input_tokens":9679,"output_tokens":4903,"acp2api_usage_settlement":` + settlementFixture + `}}`
		if passthrough {
			parseSSEUsagePassthrough(data, u)
		} else {
			(&GatewayService{}).parseSSEUsage(data, u)
		}
		require.NotNil(t, u.UsageSettlement)
	}
}
func TestACPUsageSettlementForwardAndRecord(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, status := range []string{"pending", "aggregate"} {
			t.Run(status+map[bool]string{true: "_sse", false: "_json"}[stream], func(t *testing.T) {
				meta := strings.Replace(settlementFixture, "aggregate", status, 1)
				usage := `"promptTokenCount":49840,"cachedContentTokenCount":40161,"candidatesTokenCount":4903`
				if status == "pending" {
					usage = `"promptTokenCount":0,"candidatesTokenCount":0`
				}
				body := `{"contents":[{"role":"user","parts":[{"text":"fixture"}]}]}`
				payload := `{"candidates":[{"content":{"parts":[{"text":"ok"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{` + usage + `,"acp2api_usage_settlement":` + meta + `}}`
				ct := "application/json"
				if stream {
					ct = "text/event-stream"
					payload = "data: " + payload + "\n\n"
				}
				upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{StatusCode: 200, Header: http.Header{"Content-Type": []string{ct}}, Body: io.NopCloser(strings.NewReader(payload))}}}
				c, _ := newAntigravityCompatContext("POST", "/v1beta/models/gemini-4-hydrogen:generateContent", []byte(body))
				svc := &GeminiMessagesCompatService{httpUpstream: upstream, cfg: &config.Config{}, tokenProvider: &GeminiTokenProvider{}}
				result, err := svc.ForwardNative(context.Background(), c, geminiSignalTestAccount(), "gemini-4-hydrogen", "generateContent", stream, []byte(body))
				require.NoError(t, err)
				require.NotNil(t, result.Usage.UsageSettlement)
				require.Equal(t, status, result.Usage.UsageSettlement.Status)
				repo := &openAIRecordUsageLogRepoStub{inserted: true}
				billing := newGatewayRecordUsageServiceForTest(repo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})
				err = billing.RecordUsage(context.Background(), &RecordUsageInput{Result: result, APIKey: &APIKey{ID: 10}, User: &User{ID: 1}, Account: geminiSignalTestAccount()})
				require.NoError(t, err)
				require.NotNil(t, repo.lastLog)
				require.Equal(t, result.Usage.UsageSettlement, repo.lastLog.UsageSettlement)

			})
		}
	}
}
