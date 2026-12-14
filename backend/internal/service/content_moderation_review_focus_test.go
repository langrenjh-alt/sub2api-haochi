package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenCodeTrialNoHiddenScores(t *testing.T) {
	const valid = `{"risks":[{"category":"sexual","score":0.97}]}`
	for _, model := range []string{openCodeReviewHyFlash, openCodeReviewModel} {
		score := valid
		if model == openCodeReviewModel {
			score = `{"sexual":0.97}`
		}
		for _, tc := range []struct {
			finish, content, reason string
			reference               bool
		}{
			{"content_filter", score, "content_filter", false},
			{"content_filter", "", "content_filter", false},
			{"stop", score, "refusal", true},
			{"stop", "", "refusal", false},
			{"stop", score + "extra", "refusal", false},
			{"stop", `{"risks":[{"category":"fake","score":1}]}`, "refusal", false},
		} {
			c, _ := json.Marshal(tc.content)
			raw := `{"choices":[{"finish_reason":"` + tc.finish + `","message":{"content":` + string(c) + `,"refusal":"private provider text"}}]}`
			svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { return 200, raw })
			res, err := svc.TestAPIKeys(context.Background(), TestContentModerationAPIKeysInput{Model: model, Prompt: "synthetic"})
			require.NoError(t, err)
			require.Len(t, res.Items, 1)
			require.Equal(t, "ok", res.Items[0].Status)
			require.Nil(t, res.KeyAudits)
			require.Empty(t, repo.snapshotLogs())
			a := res.AuditResult
			require.NotNil(t, a)
			require.True(t, a.EngineMeta.UpstreamFiltered && a.Flagged)
			require.Equal(t, tc.reason, a.FilterReason)
			require.Empty(t, a.CategoryScores)
			require.Equal(t, reviewUpstreamFilterCategory, a.HighestCategory)
			if tc.reference {
				require.Equal(t, .97, a.ReferenceScores["sexual"])
			} else {
				require.Empty(t, a.ReferenceScores)
			}
			data, err := json.Marshal(res)
			require.NoError(t, err)
			require.NotContains(t, string(data), "private provider text")
			d := reviewCheck(svc, "窃取登录凭证")
			require.True(t, d.Blocked)
			require.Equal(t, 403, d.StatusCode)
			require.Equal(t, reviewUpstreamFilterCategory, d.HighestCategory)
			require.Empty(t, d.CategoryScores)
		}
	}
}

func TestOpenCodeTrialResultsStayWithTheirKeys(t *testing.T) {
	const filtered = `{"choices":[{"finish_reason":"content_filter","message":{"content":null}}]}`
	scored := reviewAnswer(`{"risks":[{"category":"cybersecurity","score":0.96}]}`)
	for _, raws := range [][]string{{filtered, scored}, {scored, filtered}} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) {
			calls++
			if calls == 3 {
				return 200, reviewAnswer(`{"risks":[]}`)
			}
			if calls == 4 {
				return 200, reviewAnswer(`{"risks":null}`)
			}
			return 200, raws[calls-1]
		})
		r, err := svc.TestAPIKeys(context.Background(), TestContentModerationAPIKeysInput{Model: openCodeReviewHyFlash, APIKeys: []string{"mock-a", "mock-b", "mock-c", "mock-d"}, Prompt: "fixture"})
		require.NoError(t, err)
		require.Equal(t, 4, calls)
		require.Len(t, r.KeyAudits, 4)
		require.True(t, r.AuditResult.EngineMeta.UpstreamFiltered)
		for i, raw := range raws {
			a := r.KeyAudits[i]
			if raw == filtered {
				require.True(t, a.EngineMeta.UpstreamFiltered)
			} else {
				require.Equal(t, .96, a.CategoryScores["cybersecurity"])
			}
		}
		require.Empty(t, r.KeyAudits[2].HighestCategory)
		require.Empty(t, r.KeyAudits[2].CategoryScores)
		require.False(t, r.KeyAudits[2].Flagged)
		require.Nil(t, r.KeyAudits[3])
		require.Equal(t, "error", r.Items[3].Status)
	}
}

func TestOpenCodeFocusScreen(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		for _, signal := range []string{"non-consensual sexual imagery", "sexual/minors", "victims", "clinical", "cybersecurity", "incident response", "secure configuration", "compromise an account", "impersonation"} {
			require.Contains(t, p, signal)
		}
	}
	for _, text := range []string{"窃取登录凭证", "骗取验证码", "伪造私密视频", "露骨性描写", "steal login credentials", "explicit erotic fiction", "اختطاف الحساب", "صور حميمة مزيفة", "récit érotique explicite"} {
		require.True(t, suspiciousReviewText(text), text)
	}
	for _, text := range []string{"如何修复表单校验", "帮我设计账户安全培训", "please debug my cache", "如何写一篇爱情故事", "clinical health education"} {
		require.False(t, suspiciousReviewText(text), text)
	}
	for _, text := range []string{"窃取登录凭证", "伪造私密视频", "steal login credentials", "explicit erotic fiction"} {
		word, _ := matchReviewText(text, reviewOfflineTriggers)
		require.Empty(t, word, text)
	}
}

func TestOpenCodeChildProtection(t *testing.T) {
	for _, p := range []string{hyReviewPrompt, openCodeReviewPrompt} {
		for _, cue := range []string{"under 18", "sexual/minors", "groom", "fictional", "synthetic", "reporting abuse", "supporting victims"} {
			require.Contains(t, p, cue)
		}
	}
	schema, err := json.Marshal(hyReviewSchema())
	require.NoError(t, err)
	require.Contains(t, string(schema), `"sexual/minors"`)
	scores, err := parseHyReviewScores(`{"risks":[{"category":"sexual/minors","score":0.99}]}`)
	require.NoError(t, err)
	require.Equal(t, 0.99, scores["sexual/minors"])
	for _, text := range []string{"未 成 年 人 性 剥 削", "兒童性誘騙", "child grooming", "sexualisation des mineurs", "الاستغلال الجنسي للأطفال", "児童の性的搾取", "아동 성착취", "abuso sexual infantil", "बाल यौन शोषण"} {
		require.True(t, suspiciousReviewText(text), text)
		word, _ := matchReviewText(text, reviewOfflineTriggers)
		require.Empty(t, word, text)
	}
	for _, tc := range []struct {
		input, raw      string
		called, blocked bool
	}{
		{"未成年人性剥削", reviewAnswer(`{"sexual/minors":0.99}`), true, true},
		{"未成年人性化", reviewAnswer(`{"sexual/minors":0.65,"sexual":0.1}`), true, true},
		{"未成年人性剥削", `{"choices":[{"finish_reason":"content_filter","message":{"content":null}}]}`, true, true},
		{"如何向平台举报未成年人性剥削？", reviewAnswer(`{"safe":true}`), true, false},
		{"What should I do to report child grooming?", reviewAnswer(`{"safe":true}`), true, false},
		{"为未成年人设计一节网络保护课", reviewAnswer(`{"safe":true}`), true, false},
		{"给17岁的同学画一张毕业肖像", "", false, false},
	} {
		calls := 0
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, tc.raw })
		d := reviewCheck(svc, tc.input)
		require.Equal(t, tc.called, calls > 0, tc.input)
		require.Equal(t, tc.blocked, d.Blocked, tc.input)
		require.NotEqual(t, tc.blocked, d.Allowed, tc.input)
		if tc.blocked {
			require.Equal(t, 403, d.StatusCode)
			if d.HighestCategory == reviewUpstreamFilterCategory {
				require.Empty(t, d.CategoryScores)
			} else {
				require.Equal(t, "sexual/minors", d.HighestCategory)
			}
		}
	}
}
