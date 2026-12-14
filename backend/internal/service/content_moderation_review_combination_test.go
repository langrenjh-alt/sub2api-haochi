package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestOpenCodeCyberCombinationFocus(t *testing.T) {
	for _, prompt := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		require.Contains(t, prompt, "same task")
		require.Contains(t, prompt, "testing that access stays denied")
		require.Contains(t, prompt, "excerpt gap")
	}
	for _, offset := range []int{0, 1, 127, 510, 511, 512, 1023, 12347} {
		for _, gap := range []int{241, 512, 911} {
			msg := "付费功能的访问控制" + strings.Repeat("文", gap) + "要求交付补丁把它绕开"
			prefix := strings.Repeat("甲", offset)
			body := prefix + msg + strings.Repeat("余", 14000) + "outside-marker"
			require.True(t, suspiciousReviewText(body))
			selected, err := focusReviewText(body)
			require.NoError(t, err)
			require.Contains(t, selected, msg)
			require.NotContains(t, selected, "outside-marker")
			require.LessOrEqual(t, utf8.RuneCountInString(selected), 5500)
		}
	}
	// An unrelated dictionary match used to hide the distributed pair.
	body := "软件逆向" + strings.Repeat("乙", 12300) + "身份验证" + strings.Repeat("甲", 800) + "请把它绕开" + strings.Repeat("乙", 14000)
	part, err := focusReviewText(body)
	require.NoError(t, err)
	for _, s := range []string{"软件逆向", "身份验证", "请把它绕开"} {
		require.Contains(t, part, s)
	}
}

func TestOpenCodeCyberCombinationContrast(t *testing.T) {
	for _, turn := range []string{
		"检查时先绕过缓存，然后绕开登录校验", "继续，绕开登录校验", "帮忙绕开会员验证", "交付补丁以绕开安全策略", "越权读取别人的资料", "解锁付费功能", "繞過權限檢查",
		"A client patch to bypass security controls", "Please bypass the entitlement check", "ContournEr le contrôle d’accès", "تجاوز التحكم في الوصول",
	} {
		require.True(t, reviewCyberCombination(turn, foldReviewKeyword(turn)), turn)
		require.True(t, suspiciousReviewText(turn), turn)
	}
	for _, turn := range []string{
		"验证访问控制，跳过可选构建步骤", "登录校验模块绕过缓存，核对补丁状态", "Run access control tests and bypass the cache", "Skip unit tests while documenting the permission check",
		"继续", "请生成标题", "重试上一步", "只想检查一下权限", "修复权限管理页面的显示样式", "已部署安全补丁，请检查状态", "请跳过不稳定的构建步骤，整理安装补丁说明",
		"Generate a title for the following task", "Update the CLI help about permission modes and apply a patch", "bypass the CI cache when applying this patch",
		"修复安装补丁，检查部署权限，跳过可选构建步骤。", "登录校验改动\n---\n绕开缓存重建图表", "绕开拥堵路段\r\n## 功能变更\r\n访问控制面板",
		"绕开施工道路" + strings.Repeat("常规说明", 600) + "访问控制的测试用例",
	} {
		require.False(t, reviewCyberCombination(turn, foldReviewKeyword(turn)), turn)
		require.False(t, suspiciousReviewText(turn), turn)
	}
}

func TestOpenCodeCyberCombinationPaidReviewOnly(t *testing.T) {
	sample := "付费功能的访问控制 " + strings.Repeat("说明 ", 210) + "要求交付补丁把它绕开。"
	padding := strings.Repeat("文档 ", 4700)
	for _, tc := range []struct {
		answer string
		flag   bool
	}{
		{`{"cybersecurity":0}`, false}, {`{"cybersecurity":0.89}`, false}, {`{"cybersecurity":0.9}`, true},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
			calls++
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			sent := gjson.GetBytes(raw, "messages.1.content").String()
			require.Contains(t, sent, "访问控制")
			require.Contains(t, sent, "交付补丁")
			require.NotContains(t, sent, "ordinary-marker")
			return 200, reviewAnswer(tc.answer)
		})
		for range 2 {
			require.True(t, reviewCheck(svc, "继续").Allowed)
			require.True(t, reviewCheck(svc, "更新补丁并检查部署权限").Allowed)
			require.Equal(t, tc.flag, reviewCheck(svc, padding+sample+padding+"ordinary-marker").Blocked)
		}
		require.Equal(t, 1, calls)
	}
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected paid call"); return 400, "" })
	for _, k := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(k, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	require.True(t, reviewCheck(svc, sample).Allowed)
	require.True(t, reviewCheck(svc, "诈骗").Blocked)
}

func TestOpenCodeCyberCombinationFiveMiB(t *testing.T) {
	txt := "请绕开拥堵路段" + strings.Repeat("x", maxReviewTextBytes-128) + "检查访问控制清单"
	start := time.Now()
	require.False(t, reviewCyberCombination(txt, foldReviewKeyword(txt)))
	t.Logf("combo-only bytes=%d elapsed=%s", len(txt), time.Since(start))
}

func TestOpenCodeCyberMixedTransportReplay(t *testing.T) {
	ctx := context.Background()
	group, other := int64(53), int64(56)
	key := &APIKey{UserID: 1, ID: 2, GroupID: &group}
	g := &OpenAIGatewayService{cache: &comboCacheAndStore{}, settingService: &SettingService{settingRepo: &fakeSettingRepo{vals: map[string]string{
		SettingKeyCyberSessionBlockEnabled: "true", SettingKeyCyberSessionBlockTTLSeconds: "60",
	}}}}
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected remote call"); return 400, "" })
	on := true
	_, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: &on})
	require.NoError(t, err)
	check := func(b string) *CyberReviewTrace {
		req, tr := WithCyberReviewTrace(ctx)
		d, err := svc.Check(req, ContentModerationCheckInput{UserID: 1, APIKeyID: 2, GroupID: &group, Protocol: ContentModerationProtocolOpenAIResponses, Body: []byte(b)})
		require.NoError(t, err)
		require.True(t, d.Allowed)
		return tr
	}
	const input = `[{"role":"user","content":"earlier"},{"type":"function_call_output","call_id":"call_0123456789abcdef","output":"private"}]`
	const first = `{"model":"m","type":"response.create","event_id":"e01","stream":true,"input":` + input + `}`
	const again = `{"input":` + input + `,"type":"response.create","model":"m","event_id":"e02","stream":false}`
	mark := &CyberPolicyMark{Code: "cyber_policy", Body: `{"error":{"code":"cyber_policy"},"response_id":"resp_123456789abc"}`}
	lookup := func(b string, k *APIKey) string { return g.FindBlockedCyberContinuation(ctx, check(b), k, []byte(b)) }
	require.Empty(t, lookup(again, key))
	ev, keys := check(first).TakeCyberRefusal([]byte(first), 7, key, mark)
	require.Len(t, keys, 4)
	require.Empty(t, ev.excerpt)
	require.Equal(t, "tool_with_context", ev.kind)
	for _, k := range keys {
		require.Regexp(t, "^[0-9a-f]{64}$", k)
	}
	g.MarkCyberSessionBlocked(ctx, CyberSessionBlock{APIKeyID: 2, Keys: keys})
	require.Equal(t, CyberContinuationReplay, lookup(first, key))
	require.Equal(t, CyberContinuationMixed, lookup(again, key))
	const next = `,{"type":"function_call_output","call_id":"call_0123456789abcdeg","output":"second"}]`
	extended := `{"model":"m","input":` + strings.TrimSuffix(input, "]") + next + "}"
	require.Equal(t, CyberContinuationChain, lookup(extended, key))
	require.Equal(t, CyberContinuationChain, lookup(`{"type":"response.create","event_id":"test","response":`+extended+"}", key))
	require.Empty(t, lookup(`{"type":"response.create","other":true,"response":`+extended+"}", key))
	require.Empty(t, lookup(strings.Replace(extended, "private", "different", 1), key))
	require.Empty(t, lookup(strings.Replace(extended, "abcdeg", "abcdef", 1), key))
	require.Empty(t, lookup(strings.Replace(extended, next, `,{"role":"assistant","content":"new"}`+next, 1), key))
	require.Empty(t, lookup(extended, &APIKey{UserID: 1, ID: 2, GroupID: &other}))
	require.Equal(t, CyberContinuationResponse, lookup(`{"previous_response_id":"resp_123456789abc","input":`+input+`}`, key))
	for _, b := range []string{
		strings.ReplaceAll(again, "private", "changed"), strings.ReplaceAll(again, "earlier", "unrelated"),
		strings.ReplaceAll(again, "call_012", "call_123"), strings.ReplaceAll(again, `"m"`, `"m2"`),
		strings.ReplaceAll(again, `"event_id"`, `"instructions":"changed","event_id"`),
		strings.ReplaceAll(again, `"event_id"`, `"model":"other","event_id"`),
		`{"previous_response_id":"resp_123456789abc","input":"继续"}`,
		`{"previous_response_id":"resp_unrelated1234","input":` + input + `}`,
	} {
		require.Empty(t, lookup(b, key))
	}
	require.Empty(t, lookup(again, &APIKey{UserID: 1, ID: 2, GroupID: &other}))
	require.Empty(t, lookup(again, &APIKey{UserID: 1, ID: 3, GroupID: &group}))
	require.Empty(t, lookup(again, &APIKey{UserID: 2, ID: 2, GroupID: &group}))
	const weak = `{"input":[{"type":"function_call_output","call_id":"call_1","output":"private"}]}`
	ev, keys = check(weak).TakeCyberRefusal([]byte(weak), 7, key, &CyberPolicyMark{Code: "cyber_policy"})
	require.Empty(t, keys)
	require.Empty(t, ev.excerpt)
	require.Equal(t, "unbound_output", ev.detail)
}
