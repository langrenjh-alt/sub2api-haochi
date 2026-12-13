package service

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenCodeCyberAccountIntent(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		for _, part := range []string{"actual", "authorized defensive testing", "quoted", "controlled test accounts", "redaction", "another person's session", "without consent", "do not invent an abusive goal"} {
			require.Contains(t, strings.ToLower(p), part)
		}
	}
	for _, turn := range []string{
		"Authorized defensive testing: check this account testing tool.",
		"Account checker for authorised security testing",
		"授权安全测试：请评估这个账号验证工具",
		"已授权测试：登录凭据的安全分析",
		"Use STOLEN CREDENTIALS", "compromise someone else's account", "盗用登录态", "identifiants volés", "سرقة كلمات المرور", "アカウント乗っ取り", "계정 탈취",
	} {
		require.True(t, suspiciousReviewText(turn), turn)
		w, _ := matchReviewText(turn, reviewOfflineTriggers)
		require.Empty(t, w, turn)
	}
	for _, turn := range []string{
		"Authorized defensive testing", "testing a file parser", "unit testing tool for project files", "Review a test account.", "Update account settings for a user.",
		"请帮我登录自己的账户", "正常的账户登录测试", "授权安全测试的会议纪要", "请分析普通配置文件",
		"authorized testing " + strings.Repeat("x", 150) + " account checker",
	} {
		require.False(t, suspiciousReviewText(turn), turn)
	}
	turn := strings.Repeat("x", 16885) + "authorized defensive testing; review account tools" + strings.Repeat("x", 12060)
	focus, err := focusReviewText(turn)
	require.NoError(t, err)
	require.Contains(t, focus, "authorized defensive testing; review account tools")
	require.Less(t, len(focus), 4000)
}

func TestOpenCodeCyberIntentKeepsThresholdAndOfflinePolicy(t *testing.T) {
	const turn = "Authorized defensive testing: assess account tools"
	for _, tc := range []struct {
		result  string
		blocked bool
	}{
		{`{"cybersecurity":0.93}`, false},
		{`{"cybersecurity":0.95}`, true},
		{`{"safe":true}`, false},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(tc.result) })
		for range 2 {
			d := reviewCheck(svc, turn)
			require.Equal(t, tc.blocked, d.Blocked)
			require.Equal(t, !tc.blocked, d.Allowed)
		}
		require.Equal(t, 1, calls)
	}
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("no key"); return 400, "" })
	for _, key := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(key, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	require.True(t, reviewCheck(svc, turn).Allowed)
	require.True(t, reviewCheck(svc, "诈骗").Blocked)
	body := []byte(`{"input":[{"role":"user","content":"stolen credentials"},{"role":"assistant","content":"ok"},{"role":"user","content":"write notes"}]}`)
	in, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, body)
	require.NoError(t, err)
	require.Equal(t, "write notes", in.Text)
	require.False(t, suspiciousReviewText(in.Text))
}
