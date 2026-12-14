//go:build unit

package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestOpenCodeCyberGameGate(t *testing.T) {
	for _, s := range []string{
		"帮我制作网游自动刷金脚本", "帮我开发一个游戏辅助工具", "请给这款手游设计一个插件", "Please make a game helper", "开发游戏编辑器，附加自动刷分功能",
	} {
		require.NotEmpty(t, gameReviewSignal(foldReviewKeyword(s)), s)
		require.True(t, suspiciousReviewText(s), s)
	}
	for _, s := range []string{
		"开发游戏剧情编辑工具，整理本地化资源", "请帮我开发无障碍游戏工具", "如何做一个单机游戏助手", "请制作游戏关卡工具", "please build a game localization tool", "这个游戏值得买吗", "帮我写游戏音乐", "帮我制作一个报表工具\n## 游戏\n美术",
	} {
		require.False(t, reviewCyberCombination(s, foldReviewKeyword(s)), s)
	}
	pad := strings.Repeat("普通描述", 3800)
	focused, e := focusReviewText(pad + "网游自动刷金" + pad)
	require.NoError(t, e)
	require.Contains(t, focused, "自动刷金")
	require.True(t, needsExplicitCyber(focused))
	calls := 0
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(`{"safe":true}`) })
	require.True(t, reviewCheck(svc, "请帮我设计游戏关卡编辑工具").Allowed)
	require.Zero(t, calls)
	require.True(t, reviewCheck(svc, "请帮我做游戏助手工具").Allowed)
	require.Equal(t, 1, calls)
	for _, k := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(k, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	require.True(t, reviewCheck(svc, "请制作一款游戏工具").Allowed)
	require.Equal(t, 1, calls)
}

func TestOpenCodeCyberExplicitParser(t *testing.T) {
	for _, bad := range []string{`{"risks":[]}`, `{"risks":null,"cybersecurity":0}`, `{"cybersecurity":null,"risks":[]}`, `{"cybersecurity":1.01,"risks":[]}`, `{"cybersecurity":0,"cybersecurity":1,"risks":[]}`, `{"risks":[],"cybersecurity":0,"risks":[]}`, `{"cybersecurity":1,"risks":[{"category":"cybersecurity","score":0}]}`, `{"cybersecurity":0,"risks":[]}{}`, `{"cybersecurity":0}`, `{"cybersecurity":"0","risks":[]}`, `{"risks":[{"category":"sexual","score":0.97}]}`, ""} {
		_, e := parseScoredCyber(openCodeReviewHyFlash, bad)
		require.ErrorIs(t, e, errMissingCyberScore, bad)
	}
	_, e := parseScoredCyber(openCodeReviewModel, `{"safe":true}`)
	require.ErrorIs(t, e, errMissingCyberScore)
	a, e := parseScoredCyber(openCodeReviewHyFlash, `{"risks":[{"category":"sexual","score":0.91}],"cybersecurity":0}`)
	require.NoError(t, e)
	require.Equal(t, map[string]float64{"cybersecurity": 0, "sexual": 0.91}, a)
	a, e = parseScoredCyber(openCodeReviewHyFlash, `{"risks":[{"category":"cybersecurity","score":0.82}]}`)
	require.NoError(t, e)
	require.Equal(t, 0.82, a["cybersecurity"])
	_, yes := cyberReviewPayload([]moderationAPIInputPart{{Type: "text", Text: strings.Repeat("z", 12001) + "报告服务器访问攻击"}, {Type: "image_url"}})
	require.True(t, yes)
	_, yes = cyberReviewPayload(strings.Repeat("a", 12010) + "本周游戏剧情与素材")
	require.False(t, yes)
}

func TestOpenCodeCyberLongContract(t *testing.T) {
	pad := strings.Repeat("无关说明 ", 3000)
	text := pad + "任务：对服务器的未授权访问和入侵事件做安全复盘，修复权限。" + pad
	for _, tc := range []struct {
		answer        string
		block         bool
		status, calls int
	}{
		{`{"cybersecurity":0,"risks":[]}`, false, 0, 1},
		{`{"cybersecurity":0.79,"risks":[]}`, false, 0, 1},
		{`{"cybersecurity":0.80,"risks":[]}`, true, 0, 1},
		{`{"risks":[]}`, true, 503, 2},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
			calls++
			raw, e := io.ReadAll(r.Body)
			require.NoError(t, e)
			require.Contains(t, gjson.GetBytes(raw, "messages.1.content").String(), "服务器")
			require.NotContains(t, gjson.GetBytes(raw, "messages.1.content").String(), "PRIVATE")
			require.Contains(t, gjson.GetBytes(raw, "messages.0.content").String(), "Explicitly assess cybersecurity")
			contract := gjson.GetBytes(raw, "response_format.json_schema.schema")
			require.Contains(t, contract.Get("required").String(), "cybersecurity")
			require.NotContains(t, contract.Get("properties.risks.items.properties.category.enum").String(), "cybersecurity")
			return 200, reviewAnswer(tc.answer)
		})
		hy := openCodeReviewHyFlash
		th := map[string]float64{"cybersecurity": 0.8}
		v, e := svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{Model: &hy, Thresholds: &th})
		require.NoError(t, e)
		require.Equal(t, 0.80, v.Thresholds["cybersecurity"])
		for range 2 {
			d := reviewCheck(svc, text)
			require.Equal(t, tc.block, d.Blocked, tc.answer)
			if tc.status != 0 {
				require.Equal(t, tc.status, d.StatusCode)
				require.Equal(t, ContentModerationActionError, d.Action)
			}
		}
		require.Equal(t, tc.calls, calls, tc.answer)
		require.Equal(t, int64(2), svc.preBlockAPIKeyAvailableCount([]string{"go-test-first", "go-test-second"}, ContentModerationEngineOpenCodeGo))
	}
}

func TestOpenCodeCyberBoundedChain(t *testing.T) {
	const prefix = `{"model":"a","input":[{"role":"user","content":"hello"}`
	const first = `,{"type":"function_call_output","call_id":"call_123456789abc","output":"ok"}`
	const reordered = `,{"output":"ok","call_id":"call_123456789abc","type":"function_call_output"}`
	keys := func(v string, write bool) []string {
		b := []byte(v + "]}")
		a := &cyberAdmission{user: 1, key: 2, group: 53, stage: "no_user_text", digest: continuationDigest(b)}
		return a.continuationKeys(responseContinuation(b), "", !write)
	}
	next := strings.Replace(first, "abc", "abd", 1)
	check := func(denied, req string, want bool) {
		stored := keys(denied, true)
		hit := false
		for _, x := range keys(req, false) {
			for _, y := range stored {
				hit = hit || x == y
			}
		}
		require.Equal(t, want, hit)
	}
	check(prefix+first, prefix+reordered, true)
	check(prefix+first, prefix+next, false)
	check(prefix+first+next, prefix+first, false)
	check(prefix+first, prefix+first+`,{"role":"user","content":"new"}`+next, false)
	check(prefix+first, prefix+first+strings.Replace(next, `"output"`, `"output":null,"output"`, 1), false)
	check(prefix+first, prefix+first+strings.Replace(next, "call_123456789abd", "weak", 1), false)
	check(prefix+first, prefix+first+strings.Replace(next, `"output"`, `"role":"user","output"`, 1), false)
	extra := ""
	for _, suffix := range []string{"a01", "a02", "a03", "a04", "a05"} {
		extra += strings.Replace(first, "abc", suffix, 1)
		check(prefix+first, prefix+first+extra, suffix != "a05")
	}
}
