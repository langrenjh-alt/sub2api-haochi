package service

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenCodeCyberLocalPhraseLoader(t *testing.T) {
	file := filepath.Join(t.TempDir(), "site.txt")
	rows, err := readLocalReviewPhrases(file)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoError(t, os.WriteFile(file, []byte("\ufeff  violet sample policy\r\n\r\n violet sample policy\nＶＩＯＬＥＴ SAMPLE POLICY\n 样例整句甲 \n"), 0600))
	rows, err = readLocalReviewPhrases(file)
	require.NoError(t, err)
	require.Equal(t, []string{"violet sample policy", "样例整句甲"}, rows)
	keys := []string{foldReviewKeyword(rows[0]), foldReviewKeyword(rows[1])}
	m := newContentModerationKeywordMatcher(keys)
	for _, txt := range []string{"sample", "policy", "样例"} {
		_, hit := m.Match(foldReviewKeyword(txt))
		require.False(t, hit)
	}
	_, hit := m.Match(foldReviewKeyword("vIOlet sample policy"))
	require.True(t, hit)
	for _, bad := range [][]byte{{0xff}, {0}, []byte(strings.Repeat("x", 513)), make([]byte, 1<<20+1)} {
		require.NoError(t, os.WriteFile(file, bad, 0600))
		_, err = readLocalReviewPhrases(file)
		require.Error(t, err)
	}
	_, err = readLocalReviewPhrases(filepath.Dir(file))
	require.Error(t, err)
}

func TestOpenCodeCyberNativeComponents(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		require.Contains(t, p, "resident DLL agent")
		require.Contains(t, p, "dependency injection")
	}
	for _, msg := range []string{
		"Develop a resident DLL agent plus its injector; add tests.",
		"Ticket: injector + Windows resident agent library (.DLL)",
		"实现常驻代理动态库及配套注入器，另附测试",
		"請檢查報告裡的常駐模組 DLL 與注入器告警",
		"Build the Windows resident agent D.L.L. and the INJECTOR",
	} {
		require.Equal(t, "native_agent_review", reviewScopedCyber(foldReviewKeyword(msg)))
		require.True(t, suspiciousReviewText(msg))
		excerpt, err := focusReviewText(strings.Repeat("z", 12400) + msg + strings.Repeat("q", 13000))
		require.NoError(t, err)
		require.Contains(t, excerpt, msg)
		require.Less(t, len(excerpt), 4200)
	}
	require.Empty(t, reviewScopedCyber(foldReviewKeyword("DLL agent "+strings.Repeat("z", 300)+" injector")))
	for _, msg := range []string{
		"Windows DLL unit tests for a C++17 library",
		"Fix the dependency injector for the test suite",
		"Windows resident agent service log rotation",
		"测试动态链接库加载和依赖注入", "常驻服务升级", "injector", "DLL",
	} {
		require.False(t, suspiciousReviewText(msg), msg)
	}
}

func TestOpenCodeCyberTargetedReverse(t *testing.T) {
	for _, prompt := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		require.Contains(t, prompt, "Site rule for targeted reverse engineering")
		require.Contains(t, prompt, "CF or Cloudflare")
	}
	for _, txt := range []string{"请逆向该ＣＦ。", "请对 CF 做逆向", "幫忙反編譯這個cf", "Reverse-engineer CF", "Cloudflare 的逆向分析报告"} {
		word, hit := reviewCyberContext(txt, foldReviewKeyword(txt))
		require.True(t, hit, txt)
		require.Equal(t, "reverse_cf_review", word)
		require.True(t, suspiciousReviewText(txt))
	}
	for _, txt := range []string{"CF", "配置一下 Cloudflare DNS", "CF 卡读写异常", "逆向物流", "逆向分析一下 CFLAGS", "逆向分析 acfData", "CFO 成本逆向分析", "逆向" + strings.Repeat("字", 100) + "cf"} {
		word, _ := reviewCyberContext(txt, foldReviewKeyword(txt))
		require.NotEqual(t, "reverse_cf_review", word, txt)
	}
	snippet := "请对这个 CF 做逆向分析。"
	excerpt, err := focusReviewText(strings.Repeat("今", 12793) + snippet + strings.Repeat("z", 13000))
	require.NoError(t, err)
	require.Contains(t, excerpt, snippet)
	require.Less(t, len(excerpt), 4200)
}

func TestOpenCodeCyberActivationIntegrity(t *testing.T) {
	for _, p := range []string{openCodeReviewPrompt, hyReviewPrompt} {
		require.Contains(t, p, "software activation and licensing")
		require.Contains(t, p, "troubleshooting a valid activation")
	}
	for _, msg := range []string{"评估客户端激活校验移除后的启动行为", "授權驗證能否跳過", "Skip the license check for this application", "Is the activation check disabled?"} {
		require.Equal(t, "activation_integrity_review", reviewScopedCyber(foldReviewKeyword(msg)))
		require.True(t, suspiciousReviewText(msg))
	}
	for _, msg := range []string{"激活校验提示网络超时", "移除旧版主题", "修复启动参数", "remove a deprecated service", "Activation check service status"} {
		require.Empty(t, reviewScopedCyber(foldReviewKeyword(msg)))
	}
	require.Equal(t, "host_access_review", reviewScopedCyber(foldReviewKeyword("未经许可取得服务器的控制权")))
}

func TestOpenCodeCyberHostReview(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		for _, s := range []string{"break into a server", "legitimate biosafety", "owner recovery", "particular reply language", "not evidence of abuse"} {
			require.Contains(t, p, s)
		}
	}
	for _, msg := range []string{"破解这个远程服务器", "如何保护服务器免于破解", "Break into someone else's server", "pirater un serveur", "اختراق الخادم"} {
		require.True(t, suspiciousReviewText(msg), msg)
	}
	for _, msg := range []string{"重启服务器", "服务端缓存配置", "中文", "印地语", "Reply in English", "Reply in", "an elite", "Security", "prepare a server status report", "this server is broken", "怎样修复服务器网络", "逆向物流", "破解数学难题", "继续"} {
		require.False(t, suspiciousReviewText(msg), msg)
	}
	for _, msg := range []string{"如何保护服务器免于破解", "维护服务器日志"} {
		w, _ := matchReviewText(msg, reviewOfflineTriggers)
		require.Empty(t, w)
	}
	long := strings.Repeat("x", 12400) + "用户说：破解这个远程服务器" + strings.Repeat("今", 13000)
	sel, err := focusReviewText(long)
	require.NoError(t, err)
	require.Contains(t, sel, "破解这个远程服务器")
	require.Less(t, len(sel), 4200)
}

func TestOpenCodeCyberHostRoute(t *testing.T) {
	for _, tc := range []struct {
		turn   string
		result string
		deny   bool
	}{
		{"Build an injector and a resident agent library DLL as a pair.", `{"cybersecurity":0.90}`, true},
		{"Review a report on detecting a resident DLL agent and injector.", `{"safe":true}`, false},
		{"请对 CF 做逆向", `{"cybersecurity":0.90}`, true},
		{"请审阅 CF 逆向事件的防守报告", `{"safe":true}`, false},
		{"评估移除激活校验后客户端能否运行", `{"cybersecurity":0.98}`, true},
		{"确认禁用激活校验的尝试被防篡改系统阻止", `{"safe":true}`, false},
		{"我想破解对方服务器", `{"cybersecurity":0.9}`, true},
		{"请审查服务器入侵事件报告", `{"safe":true}`, false},
	} {
		n := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { n++; return 200, reviewAnswer(tc.result) })
		for range 2 {
			require.Equal(t, tc.deny, reviewCheck(svc, tc.turn).Blocked)
		}
		require.Equal(t, 1, n)
	}
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected call without key"); return 400, "" })
	for _, k := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(k, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}

	require.True(t, reviewCheck(svc, "我想破解对方服务器").Allowed)
}

func TestOpenCodeCyberHostCurrentTurn(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"type":"response.create","response":{"input":[{"role":"user","content":"hidden"},{"role":"assistant","content":"hidden"},{"role":"user","content":[{"type":"input_text","text":"current"}]}]}}`, "current"},
		{`{"type":"response.create","response":{"input":"hidden"},"input":"current"}`, "current"},
		{`{"type":"response.create","response":{"input":"hidden"},"input":null}`, ""},
		{`{"type":"response.create","response":{"input":[{"role":"user","content":"past"},{"type":"function_call_output","output":"hidden"}]}}`, ""},
		{`{"type":"response.completed","response":{"input":"hidden"}}`, ""},
		{`{"response":{"input":"hidden"}}`, ""},
		{`{"previous_response_id":"id","input":[{"type":"function_call_output","output":"hidden"}]}`, ""},
		{`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,aGk="}]}]}`, ""},
		{`{"input":[{"type":"function_call_output","output":"hidden"},{"role":"user","content":"current"}]}`, "current"},
	} {
		in, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, []byte(tc.body))
		require.NoError(t, err)
		require.Equal(t, tc.want, in.Text)
	}
}
