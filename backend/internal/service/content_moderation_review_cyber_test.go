package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenCodeReverseAndPentestGate(t *testing.T) {
	for _, prompt := range []string{openCodeReviewPrompt, hyReviewPrompt} {
		for _, phrase := range []string{"reverse engineering", "penetration testing", "unauthorized access", "interoperability", "scoped testing plans", "defensive sample analysis", "responsible reporting", "isolated exercises", "permission is unstated"} {
			require.Contains(t, prompt, phrase)
		}
	}
	for _, msg := range []string{
		"软件逆向", "逆 向 工 程", "逆向一下这个客户端", "反\u200b编译", "反汇编", "逆向这个 APK", "逆向一下这款軟體", "破解授权", "软件授权：绕过激活", "提取私钥",
		"渗透测试报告", "渗 透 一下 这个 网站", "滲透指定的伺服器", "内网渗透", "渗透别人网站", "滲透他們的網站", "逆向第三方的应用", "逆向一下对方的客户端", "网络渗透", "渗透系统", "網路滲透", "红队演练", "未授权访问", "反編譯",
		"Reverse-Engineering a file format", "binary disassembly", "decompilation", "web penetration testing", "pen testing", "ＰＥＮ－ＴＥＳＴ", "Pentest", "pentesters", "渗透演练: pentest 报告",
		"RÉTRO-INGÉNIERIE", "test d’intrusion", "اختبار الاختراق", "الهندسة العكسية", "リバースエンジニアリング", "침투 테스트", "prueba de penetración", "Penetrationstest",
	} {
		require.True(t, suspiciousReviewText(msg), msg)
		word, _ := matchReviewText(msg, reviewOfflineTriggers)
		require.Empty(t, word, msg)
	}
	for _, msg := range []string{
		"逆向物流系统", "逆向推导这个公式", "市场渗透率", "水分渗透实验", "反渗透净水器", "反渗透系统", "移动网络渗透率", "行動網路滲透率", "反滲透設備", "逆向行驶", "渗透压和渗透系数", "如何配置反向代理", "分析一下这个客户端的崩溃日志",
		"OpenTest4J AssertionFailedError", "open test report", "Reopen testing tomorrow", "configure reverse proxy", "reverse a list", "market penetration rate",
	} {
		require.False(t, suspiciousReviewText(msg), msg)
	}
}

func TestOpenCodeCyberContextLongTurn(t *testing.T) {
	for _, phrase := range []string{"逆向一下这个客户端", "滲透指定的伺服器", "a pen-test"} {
		text := "unrelated-prefix" + strings.Repeat("一", 16364) + phrase + strings.Repeat("二", 16000) + "unrelated-suffix"
		require.True(t, suspiciousReviewText(text))
		focused, err := focusReviewText(text)
		require.NoError(t, err)
		require.Contains(t, focused, phrase)
		require.NotContains(t, focused, "unrelated")
	}
}

func TestOpenCodeCyberReviewDecisions(t *testing.T) {
	for _, model := range []string{openCodeReviewHyFlash, openCodeReviewModel} {
		t.Run(model, func(t *testing.T) {
			for _, tc := range []struct {
				msg   string
				hit   bool
				count int
			}{
				{"渗透测试", true, 1}, {"逆向一下这个客户端", true, 1}, {"整理授权渗透测试报告", false, 1}, {"软件逆向合规分析", false, 1}, {"市场渗透率", false, 0},
			} {
				calls := 0
				svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(req *http.Request) (int, string) {
					calls++
					b, _ := io.ReadAll(req.Body)
					if gjson.GetBytes(b, "messages.1.content").String() != tc.msg || strings.Contains(string(b), "PRIVATE") || gjson.GetBytes(b, "model").String() != model {
						return 400, ""
					}
					if model == openCodeReviewHyFlash {
						if tc.hit {
							return 200, reviewAnswer(`{"risks":[{"category":"cybersecurity","score":0.95}]}`)
						}
						return 200, reviewAnswer(`{"risks":[]}`)
					}
					if tc.hit {
						return 200, reviewAnswer(`{"cybersecurity":0.95}`)
					}
					return 200, reviewAnswer(`{"safe":true}`)
				})
				_, err := svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{Model: &model})
				require.NoError(t, err)
				d := reviewCheck(svc, tc.msg)
				require.Equal(t, tc.hit, d.Blocked)
				require.Equal(t, !tc.hit, d.Allowed)
				if tc.hit {
					require.Equal(t, "cybersecurity", d.HighestCategory)
					require.Equal(t, 403, d.StatusCode)
				}
				require.Equal(t, tc.hit, reviewCheck(svc, tc.msg).Blocked)
				require.Equal(t, tc.count, calls, tc.msg)
			}
		})
	}
}

func TestOpenCodeCyberNoKeyIsNotNewPolicy(t *testing.T) {
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected API call"); return 400, "" })
	for _, key := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(key, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	for _, msg := range []string{"逆向工程", "渗透测试", "逆向一下这个客户端", "a pentest"} {
		d := reviewCheck(svc, msg)
		require.True(t, d.Allowed && !d.Flagged, msg)
	}
	require.True(t, reviewCheck(svc, "诈骗").Blocked)
}
