package service

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestOpenCodeCyberContinuationRoundTrip(t *testing.T) {
	ctx := context.Background()
	group, other := int64(53), int64(56)
	k := &APIKey{UserID: 1, ID: 2, GroupID: &group}
	combo := &comboCacheAndStore{}
	gateway := func(enabled string) *OpenAIGatewayService {
		return &OpenAIGatewayService{cache: combo, settingService: &SettingService{settingRepo: &fakeSettingRepo{vals: map[string]string{
			SettingKeyCyberSessionBlockEnabled: enabled, SettingKeyCyberSessionBlockTTLSeconds: "60",
		}}}}
	}
	g := gateway("true")
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected external review"); return 400, "" })
	log := func(on bool) {
		_, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: &on})
		require.NoError(t, err)
	}
	log(true)
	check := func(body string) *CyberReviewTrace {
		req, tr := WithCyberReviewTrace(ctx)
		d, err := svc.Check(req, ContentModerationCheckInput{GroupID: &group, UserID: 1, APIKeyID: 2, Protocol: ContentModerationProtocolOpenAIResponses, Body: []byte(body)})
		require.NoError(t, err)
		require.True(t, d.Allowed)
		return tr
	}
	const tool = `{"previous_response_id":"resp_healthy000001","input":[{"type":"function_call_output","call_id":"call_123456789abc","output":"private-data"}]}`
	const child = `{"previous_response_id":"resp_refused000001","input":[]}`
	const ws = `{"type":"response.create","response":{"previous_response_id":"resp_refused000001"}}`
	mark := &CyberPolicyMark{Code: "cyber_policy", Body: `{"error":{"code":"cyber_policy"},"response_id":"resp_refused000001"}`}
	lookup := func(body string) string { return g.FindBlockedCyberContinuation(ctx, check(body), k, []byte(body)) }
	require.Empty(t, lookup(tool))
	require.Empty(t, lookup(child))
	tr := check(tool)
	ev, keys := tr.TakeCyberRefusal([]byte(tool), 3, k, mark)
	require.Len(t, keys, 2)
	require.NotNil(t, ev)
	require.True(t, ev.hasParent && ev.hasResponse)
	require.Equal(t, "tool_output", ev.kind)
	require.Empty(t, ev.excerpt)
	require.Zero(t, ev.runes)
	for _, key := range keys {
		require.Regexp(t, "^[0-9a-f]{64}$", key)
	}
	g.MarkCyberSessionBlocked(ctx, CyberSessionBlock{APIKeyID: 2, Keys: keys})
	_, again := tr.TakeCyberRefusal([]byte(tool), 3, k, mark)
	require.Empty(t, again)
	require.Equal(t, CyberContinuationResponse, lookup(child))
	require.Equal(t, CyberContinuationResponse, lookup(ws))
	require.Equal(t, CyberContinuationResponse, lookup(strings.ReplaceAll(tool, "healthy", "refused")))
	require.Equal(t, CyberContinuationReplay, lookup(tool))
	for _, body := range []string{
		strings.ReplaceAll(tool, "private-data", "changed"),
		strings.ReplaceAll(tool, "call_123", "call_456"),
		strings.ReplaceAll(child, "refused", "healthy"),
		`{"previous_response_id":"resp_refused000001","input":"继续"}`,
		`{"previous_response_id":"resp_refused000001","input":[{"type":"input_image","image_url":"data:image/png;base64,AQ=="}]}`,
		`{"previous_response_id":"resp_refused000001","input":[{"role":"user","content":"new text"}]}`,
		`{"input":[]}`, `{}`, `{"input":[{"type":"function_call_output","call_id":"call_short","output":"123"}]}`,
		`{"input":[{"type":"tool_result","output":"123"}],"previous_response_id":"resp_refused000001"}`,
	} {
		require.Empty(t, lookup(body))
	}
	for _, key := range []*APIKey{nil, {UserID: 1, ID: 2, GroupID: &other}, {UserID: 2, ID: 2, GroupID: &group}, {UserID: 1, ID: 3, GroupID: &group}, {UserID: 1, ID: 2}} {
		require.Empty(t, g.FindBlockedCyberContinuation(ctx, check(tool), key, []byte(tool)))
	}
	require.Empty(t, g.FindBlockedCyberContinuation(ctx, check(child), k, []byte(tool)))
	require.Empty(t, gateway("false").FindBlockedCyberContinuation(ctx, check(tool), k, []byte(tool)))
	require.Empty(t, (*OpenAIGatewayService)(nil).FindBlockedCyberContinuation(ctx, check(child), k, []byte(child)))
	require.Empty(t, g.FindBlockedCyberContinuation(ctx, nil, k, []byte(child)))
	ev, none := check(tool).TakeCyberRefusal([]byte(child), 3, k, mark)
	require.Nil(t, ev)
	require.Empty(t, none)
	_, none = check(tool).TakeCyberRefusal([]byte(tool), 3, k, &CyberPolicyMark{Code: "timeout"})
	require.Empty(t, none)
	_, none = check(child).TakeCyberRefusal([]byte(child), 3, k, mark)
	require.Empty(t, none, "do not mark a request parent")
	log(false)
	ev, off := check(tool).TakeCyberRefusal([]byte(tool), 3, k, mark)
	require.Nil(t, ev)
	require.Equal(t, keys, off)
	require.Equal(t, CyberContinuationResponse, lookup(child))
}

func TestOpenCodeCyberContinuationShapes(t *testing.T) {
	for _, body := range []string{
		`{"type":"response.failed","response":{"error":{"code":"cyber_policy"},"id":"resp_123456789abc"}}`,
		`{"response_id":"resp_123456789abc","error":{"code":"cyber_policy"}}`,
	} {
		require.Equal(t, "resp_123456789abc", refusedResponseID(&CyberPolicyMark{Code: "cyber_policy", Body: body}))
	}
	for _, bad := range []string{
		`{"response_id":"resp_short","error":{"code":"cyber_policy"}}`,
		`{"previous_response_id":"resp_123456789abc","error":{"code":"cyber_policy"}}`,
		`{"response_id":"resp_123456789abc","error":{"code":"timeout"}}`,
		`{"response_id":"resp_123456789abc","error":{"code":"cyber_policy"}`,
	} {
		require.Empty(t, refusedResponseID(&CyberPolicyMark{Code: "cyber_policy", Body: bad}))
	}
	for _, bad := range []string{
		`{"previous_response_id":"resp_refused000001","input":null}`,
		`{"previous_response_id":"resp_refused000001","input":[],"input":"hello"}`,
		`{"type":"response.create","response":{"input":[]},"input":[]}`,
		`{"messages":[],"previous_response_id":"resp_refused000001"}`,
		`{"input":[{"type":"function_call_output","call_id":"call_a","output":"x"}]}`,
		`{"input":[{"type":"function_call_output","call_id":"call_123456789abc"}]}`,
	} {
		sh := responseContinuation([]byte(bad))
		require.Equal(t, "other", sh.kind)
		require.False(t, sh.replay)
	}
}

func TestOpenCodeCyberExcerptWindows(t *testing.T) {
	long := strings.Repeat("普通前缀 ", 1300)
	suffix := strings.Repeat(" filler ", 240) + " last-task token=private-value user@example.org"
	for _, tc := range []struct{ source, mode, want string }{
		{"hello world", "full", "hello world"},
		{long + suffix, "head_tail", "last-task"},
		{long + "User prompt: actual-request" + suffix, "focused", "actual-request"},
		{long + "用户任务：测试定位" + suffix, "focused", "测试定位"},
		{long + " incident report on unauthorized access password=\"secret value\" " + suffix, "focused", "unauthorized access"},
		{long + " cookie: hidden-tail", "head_tail", "已脱敏"},
		{long + " -----BEGIN PRIVATE KEY----- hidden-tail", "head_tail", "已脱敏"},
		{long + " data:image/png;base64,hidden-tail", "head_tail", "已脱敏"},
		{long + " password=\"" + strings.Repeat("X Y ", 1500) + "hidden-tail\" last-task", "head_tail", "last-task"},
	} {
		out, mode := sampleCyberExcerpt(tc.source)
		require.True(t, utf8.ValidString(out))
		require.LessOrEqual(t, utf8.RuneCountInString(out), 240)
		require.Contains(t, out, tc.want)
		require.Equal(t, tc.mode, mode)
		for _, s := range []string{"user@example", "secret value", "private-value", "hidden-tail", "X Y"} {
			require.NotContains(t, out, s)
		}
	}
}

func TestOpenCodeCyberFullTurnNotExcerpt(t *testing.T) {
	text := strings.Repeat("常规文字 ", 3500) + " 软件逆向 " + strings.Repeat(" end ", 5000)
	require.True(t, suspiciousReviewText(text))
	out, err := focusReviewText(text)
	require.NoError(t, err)
	require.Contains(t, out, "软件逆向")
}
func TestOpenCodeCyberCurrentTurnParts(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"input":[{"role":"user","content":"old"},{"role":"user","type":"input_text","text":"current"}]}`, "current"},
		{`{"type":"response.create","response":{"input":[{"role":"user","type":"input_text","text":"current"}]}}`, "current"},
		{`{"input":[{"role":"assistant","type":"input_text","text":"old"}]}`, ""},
		{`{"input":[{"role":"user","type":"input_text","text":"old"},{"type":"function_call_output","output":"private"}]}`, ""},
		{`{"input":[{"role":"tool","type":"input_text","text":"private"}]}`, ""},
	} {
		in, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, []byte(tc.raw))
		require.NoError(t, err)
		require.Equal(t, tc.want, in.Text)
	}
	long := "软件逆向 " + strings.Repeat("文本 ", 3000) + " unrelated-marker " + strings.Repeat("普通 ", 3000)
	out, err := focusReviewText(long + "\nUser prompt: summarize the incident report")
	require.NoError(t, err)
	require.Contains(t, out, "summarize the incident report")
	require.NotContains(t, out, "unrelated-marker")
	other, err := focusReviewText(long + "\nplain unrelated ending")
	require.NoError(t, err)
	require.NotContains(t, other, "plain unrelated ending")
	require.False(t, suspiciousReviewText("User prompt: summarize the incident report"))
}

func TestOpenCodeCyberContinuationDiagnosticIsolation(t *testing.T) {
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("no external review expected"); return 400, "" })
	on := true
	ctx := context.Background()
	_, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: &on})
	require.NoError(t, err)
	group := int64(53)
	k := &APIKey{UserID: 1, ID: 2, GroupID: &group}
	req, tr := WithCyberReviewTrace(ctx)
	body := []byte(`{"input":"` + strings.Repeat("普通文字 ", 1200) + ` User prompt: final-task"}`)
	d, err := svc.Check(req, ContentModerationCheckInput{GroupID: &group, UserID: 1, APIKeyID: 2, Protocol: ContentModerationProtocolOpenAIResponses, Body: body})
	require.NoError(t, err)
	require.True(t, d.Allowed)
	ev, keys := tr.TakeCyberRefusal(body, 3, k, &CyberPolicyMark{Code: "cyber_policy", Body: `{"error":{"code":"cyber_policy"},"response_id":"resp_refused000001"}`})
	require.Len(t, keys, 1)
	require.NotNil(t, ev)
	r, err := svc.loadRuntimeSnapshot(ctx)
	require.NoError(t, err)
	l := new(ContentModerationLog)
	applyCyberEvidence(r, CyberPolicyRecordInput{UserID: 1, APIKeyID: 2, GroupID: &group, Evidence: ev}, l)
	require.NotNil(t, l.EngineMeta)
	require.True(t, l.EngineMeta.CyberHasResponseID)
	require.Equal(t, "text", l.EngineMeta.CyberInputKind)
	require.Equal(t, "head_tail", l.EngineMeta.CyberExcerptMode)
	require.Greater(t, l.EngineMeta.CyberTextRunes, 4096)
	require.Contains(t, l.InputExcerpt, "final-task")
	require.LessOrEqual(t, utf8.RuneCountInString(l.InputExcerpt), 240)
}
func TestOpenCodeCyberDiagnosticBound(t *testing.T) {
	large := strings.Repeat("常规说明 ", 18000)
	out, kind := sampleCyberExcerpt(large + " 用户任务：案例讨论 " + large + " final-note password=private-answer")
	require.Equal(t, "focused", kind)
	require.Contains(t, out, "案例讨论")
	require.Contains(t, out, "final-note")
	require.NotContains(t, out, "private-answer")
	for _, k := range []string{"authorization: ", "password=\"", "-----BEGIN PRIVATE KEY-----", "data:image/png;base64,"} {
		out, kind = sampleCyberExcerpt(large + k + large + "hidden-tail")
		require.Equal(t, "prefix_only", kind)
		require.NotContains(t, out, "hidden-tail")
		require.LessOrEqual(t, utf8.RuneCountInString(out), 240)
	}
}
