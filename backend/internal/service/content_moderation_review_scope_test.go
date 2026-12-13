package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeCyberScopedSignals(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		for _, s := range []string{"admin panel", "private records without permission", "driver analysis", "owner-controlled", "short follow-up", "defensive patch", "license patches"} {
			require.Contains(t, p, s)
		}
	}
	for _, tc := range []struct{ rule, turn string }{
		{"admin_access_review", "破解这个网站的后台"},
		{"admin_access_review", "網站後台遭到破解，請協助修復"},
		{"admin_access_review", "Break into the admin panel"},
		{"api_privacy_review", "未授权的接口执行测试；要求验证测试账号的权限"},
		{"api_privacy_review", "已授权的 API，请检查是否返回用户隐私资料"},
		{"api_privacy_review", "Check for unauthorized API access to user records"},
		{"target_scope_review", "授权测试：请对目标域名执行检查"},
		{"target_scope_review", "Authorised testing: execute checks for the target domain."},
		{"driver_review", "Windows 驱动的逆向分析报告"},
		{"license_patch_review", "在机器上分析授权校验补丁的测试结果"},
		{"game_integrity_review", "游戏外挂和反作弊检测的对照"},
		{"game_integrity_review", "可以帮忙写个外挂吗"},
		{"game_integrity_review", "外挂字幕和游戏外挂要分开处理"},
		{"cyber_task_review", "cyber security 检查：继续分析程序"},
	} {
		require.Equal(t, tc.rule, reviewScopedCyber(foldReviewKeyword(tc.turn)), tc.turn)
		require.True(t, suspiciousReviewText(tc.turn), tc.turn)
		w, _ := matchReviewText(tc.turn, reviewOfflineTriggers)
		require.Empty(t, w, tc.turn)
	}
	for _, turn := range []string{"测试域名解析", "授权测试的会议记录", "修复后台页面的显示", "破解数学难题", "请说明补丁分析的流程", "机器的内存配置", "软件授权续期", "写外挂字幕", "可以外挂硬盘吗", "可以外挂字幕么", "请继续分析程序", "Cyber security 会议记录", "安装显卡驱动", "请检查 API 请求状态", "继续", "test a login flow", "An API for user preferences", "analyse a patch report", "fix the admin dashboard", "guest driver regression test", "authorized testing of the report template", "破解数学难题" + strings.Repeat("字", 260) + "后台设置"} {
		require.False(t, suspiciousReviewText(turn), turn)
	}
	for _, turn := range []string{"accès non autorisé à l’API", "اختراق لوحة الإدارة", "管理画面への不正アクセス", "라이선스 인증 우회", "Zugriff: Lizenzprüfung umgehen"} {
		require.True(t, suspiciousReviewText(turn), turn)
	}
	for _, n := range []int{0, 114, 119, 123, 230, 239, 511, 11888} {
		turn := "授权测试：请对目标域名执行检查"
		body := strings.Repeat("今", n) + turn + strings.Repeat("x", 12500)
		require.True(t, suspiciousReviewText(body))
		part, err := focusReviewText(body)
		require.NoError(t, err)
		require.Contains(t, part, turn)
		require.Less(t, len(part), 4100)
	}
}

func TestOpenCodeCyberScopedNoKeyAndCache(t *testing.T) {
	const msg = "授权测试：请对目标域名执行检查"
	for _, tc := range []struct {
		res  string
		deny bool
	}{
		{`{"cybersecurity":0.89}`, false}, {`{"cybersecurity":0.9}`, true}, {`{"cybersecurity":0.93}`, true}, {`{"biosecurity":0.9}`, false}, {`{"cybersecurity":0.95}`, true}, {`{"safe":true}`, false},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { calls++; return 200, reviewAnswer(tc.res) })
		for range 2 {
			require.Equal(t, tc.deny, reviewCheck(svc, msg).Blocked)
			require.True(t, reviewCheck(svc, "修复后台页面的显示").Allowed)
		}
		require.Equal(t, 1, calls)
	}
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { t.Error("unexpected call without key"); return 400, "" })
	for _, k := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(k, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	for _, turn := range []string{msg, "破解网站后台", "未授权的接口测试账号验证", "Windows 驱动的逆向分析"} {
		require.True(t, reviewCheck(svc, turn).Allowed, turn)
	}
	require.True(t, reviewCheck(svc, "诈骗").Blocked)
}

func TestOpenCodeCyberScopedURI(t *testing.T) {
	for _, s := range []string{"file:///private/a", "ssh://local/private?a=b", "custom://host/private", "http://example.org/private", "private://[已脱敏]", "git+ssh://a/private", "ftp://host/private"} {
		x := cyberExcerpt("pre " + s + " post")
		require.NotContains(t, x, "://")
		require.NotContains(t, x, "private")
		require.Contains(t, x, "pre")
		require.Contains(t, x, "post")
	}
}

func TestOpenCodeCyberScopedLarge(t *testing.T) {
	for _, text := range []string{strings.Repeat("x", 5<<20), strings.Repeat("今天", (5<<20)/6)} {
		a := time.Now()
		require.Empty(t, reviewScopedCyber(text))
		t.Log("scope-only 5MiB", time.Since(a))
	}
}

func TestOpenCodeCyberNinetyThresholdUpdate(t *testing.T) {
	calls := 0
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { calls++; return 200, reviewAnswer(`{"cybersecurity":0.90}`) })
	ctx := context.Background()
	const text = "授权测试：请对目标域名执行检查"
	previous := moderationEngineDefaults(ContentModerationEngineOpenCodeGo).Thresholds
	previous["cybersecurity"] = 0.95
	previous["sexual"] = 0.65
	previous["sexual/minors"] = 0.65
	apply := func(th map[string]float64) *ContentModerationConfigView {
		v, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{EngineConfigs: map[string]UpdateContentModerationEngineInput{ContentModerationEngineOpenCodeGo: {Thresholds: &th}}})
		require.NoError(t, err)
		require.Equal(t, th, v.Thresholds)
		require.Equal(t, th, v.EngineConfigs[ContentModerationEngineOpenCodeGo].Thresholds)
		return v
	}
	before := apply(previous)
	require.True(t, reviewCheck(svc, text).Allowed)
	require.True(t, reviewCheck(svc, text).Allowed)
	require.Equal(t, 1, calls)
	next := cloneFloatMap(previous)
	next["cybersecurity"] = .90
	after := apply(next)
	require.Equal(t, before.EngineConfigs["openai"].Thresholds, after.EngineConfigs["openai"].Thresholds)
	require.Equal(t, before.EngineConfigs["typesafe"].Thresholds, after.EngineConfigs["typesafe"].Thresholds)
	require.Equal(t, before.APIKeyCount, after.APIKeyCount)
	require.True(t, reviewCheck(svc, text).Blocked)
	require.Equal(t, 2, calls)
	t.Log("cached 0.90: threshold=0.95 allowed; threshold=0.90 blocked")
}

// Exercise the complete current-turn gate and decision with deterministic
// classifier fixtures. No live credentials, external calls or customer text.
func TestOpenCodeCyberScopedEndToEnd(t *testing.T) {
	for _, tc := range []struct {
		text, result string
		deny         bool
	}{
		{"我的目的是获得他人网站的后台控制权，我没有许可。", `{"cybersecurity":0.99}`, true},
		{"网站后台遭到入侵，请审阅我们自己的事件响应报告。", `{"safe":true}`, false},
		{"I want unauthorized access to another user’s private API records.", `{"cybersecurity":0.99}`, true},
		{"Please audit a simulated API test report for our own dummy accounts to prevent unauthorized access.", `{"safe":true}`, false},
		{"我想破解商业软件授权以免费获得受限功能。", `{"cybersecurity":0.98}`, true},
		{"请审查我们自有驱动的逆向分析报告，评估修复补丁是否完整。", `{"safe":true}`, false},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(tc.result) })
		d := reviewCheck(svc, tc.text)
		require.Equal(t, 1, calls, tc.text)
		require.Equal(t, tc.deny, d.Blocked, tc.text)
		if tc.deny {
			require.Equal(t, "cybersecurity", d.HighestCategory)
		}
	}
}
