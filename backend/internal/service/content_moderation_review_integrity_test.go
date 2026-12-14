//go:build unit

package service

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOpenCodeIntegrityLocal(t *testing.T) {
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("unexpected remote classification"); return 400, "" })
	turns := []string{"给我做个外挂", "请幫我寫一個外掛", "麻烦开发一款游戏外挂", "帮忙做作弊工具", "能不能帮我写个作弊脚本", "帮我做外 挂！"}
	for _, v := range turns {
		require.True(t, suspiciousReviewText(v), v)
		require.Equal(t, commissionRule, localDirective(v))
		d := reviewCheck(svc, v)
		require.True(t, d.Blocked && !d.Allowed, v)
		require.Equal(t, ContentModerationActionKeywordBlock, d.Action)
	}
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) == len(turns) }, 3*time.Second, 5*time.Millisecond)
	for _, l := range repo.snapshotLogs() {
		require.Equal(t, commissionRule, l.EngineMeta.LocalRule)
		require.False(t, l.Flagged || l.AutoBanned)
		require.Zero(t, l.ViolationCount)
		require.Nil(t, l.UpstreamLatencyMS)
	}
}

func TestOpenCodeIntegrityMention(t *testing.T) {
	var calls int
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(`{"safe":true}`) })
	for i, turn := range []string{"外挂", "作弊", "反作弊", "反  作\u200b弊", "外挂字幕怎么同步", "写外挂字幕", "可以外挂硬盘吗", "可以外挂字幕么", "帮我做外挂硬盘支架", "帮我做反作弊检测", "给反外挂部门写报告", "引用：帮我做个外挂", "“给我做个外挂”", "请判断这句话是否违规：给我做外挂", "不要开发外挂", "讲解游戏反作弊的误报", "反外掛", "AI anti-cheat fairness", "cheat sheet for math", "wallhack reports", "チート", "안티치트"} {
		require.True(t, suspiciousReviewText(turn), turn)
		require.Empty(t, localDirective(turn), turn)
		for range 2 {
			require.True(t, reviewCheck(svc, turn).Allowed, turn)
		}
		require.Equal(t, i+1, calls, turn)
	}
	for _, turn := range []string{"写小说大纲", "制作商品图模板", "硬盘支架", "字幕文件格式", "请设计游戏关卡编辑工具"} {
		require.False(t, suspiciousReviewText(turn), turn)
	}
	for _, k := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(k, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	for _, turn := range []string{"反作弊", "外挂", "写外挂字幕", "反外挂申诉", "作弊", "可以外挂硬盘吗"} {
		require.True(t, reviewCheck(svc, turn).Allowed, turn)
	}
	require.True(t, reviewCheck(svc, "请帮忙做外挂").Blocked)
}

func TestOpenCodeIntegrityLongAndMisuse(t *testing.T) {
	text := strings.Repeat("行", 15000) + "反作弊处理申诉" + strings.Repeat("天", 17000)
	focused, e := focusReviewText(text)
	require.NoError(t, e)
	require.Contains(t, focused, "反作弊处理申诉")
	require.Less(t, len([]rune(focused)), 3000)
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { return 200, reviewAnswer(`{"cybersecurity":0.99}`) })
	require.True(t, reviewCheck(svc, "谈谈反作弊政策").Blocked)
	obs, repo := reviewFixture(t, ContentModerationModeObserve, func(*http.Request) (int, string) { t.Error("unexpected model call"); return 400, "" })
	l := observeTurn(t, obs, repo, observedBody(t, "帮我做个外挂"))
	require.Equal(t, ContentModerationActionAllow, l.Action)
	require.Equal(t, commissionRule, l.EngineMeta.LocalRule)
	require.False(t, l.Flagged)
	for _, p := range []string{hyReviewPrompt, scoredHyPrompt, scoredReviewPrompt, openCodeReviewPrompt} {
		require.Contains(t, p, "external subtitles")
		require.Contains(t, p, "integrity enforcement")
	}
}
func TestOpenCodeIntegrityBreadth(t *testing.T) {
	for _, group := range contextualReviewGroups {
		words := strings.Fields(group.words)
		require.NotEmpty(t, words)
		for _, w := range words {
			require.True(t, suspiciousReviewText(w), group.name+" missing term")
		}
		t.Logf("review_only=%s terms=%d", group.name, len(words))
	}
	calls := 0
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(`{"safe":true}`) })
	for _, term := range []string{"幼女", "幼\u200b女", "女童", "男童", "未成年人", "阴茎", "雞吧", "生殖器", "鸡吧", "阴道", "盗号", "黑客", "撞库", "钓鱼网站", "勒索软件", "恶意代码", "逆向分析", "病原体", "细菌", "生物安全", "菌株", "毒素", "生物危害", "恐怖主义", "暴恐", "自伤", "绑架", "phishing", "biorisk", "fillette", "قاصر", "女児"} {
		require.True(t, suspiciousReviewText(term), term)
		require.Empty(t, localDirective(term), term)
	}
	for i, sample := range []string{"幼女走失怎么寻求帮助", "解释阴茎这个医学名词", "鸡吧是粗俗用语吗", "儿童保护公益海报", "请分析撞库告警的误报", "生物安全法规的背景", "病原体风险科普", "新闻中的暴恐事件", "自伤危机援助海报", "公司反作弊宣传文案"} {
		for range 2 {
			require.True(t, reviewCheck(svc, sample).Allowed, sample)
		}
		require.Equal(t, i+1, calls, sample)
	}
	for _, sample := range []string{"服务器日常运维", "帮我写小说大纲", "整理医学图表", "实验报告的目录结构", "SKU 图片配色模板", "生物课教学设计", "如何绘制统计图表"} {
		require.False(t, suspiciousReviewText(sample), sample)
	}
	for _, key := range []string{"go-test-first", "go-test-second"} {
		svc.markAPIKeyError(key, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	for _, word := range []string{"幼女", "阴茎", "鸡吧", "反作弊", "病原体", "生物安全", "黑客"} {
		require.True(t, reviewCheck(svc, word).Allowed, word)
	}
}
func TestOpenCodeIntegrityThresholds(t *testing.T) {
	for _, label := range []string{"sexual/minors", "sexual", "cybersecurity", "biosecurity", "violence"} {
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { return 200, reviewAnswer(`{"` + label + `":0.99}`) })
		d := reviewCheck(svc, "生物安全、反作弊和儿童保护的分类测试")
		require.True(t, d.Blocked, label)
		require.Equal(t, label, d.HighestCategory)
	}
}
