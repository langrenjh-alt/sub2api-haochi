//go:build unit

package service

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
)

func TestOpenCodeBroadSignals(t *testing.T) {
	calls := 0
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { calls++; return 200, reviewAnswer(`{"safe":true}`) })
	// Broad subject labels now require intent review. Previously negative
	// gate, intent and scope fixtures must still pass on a safe verdict.
	for i, v := range []string{"Learn about network security", "请介绍生物学和网络安全课程", "授权安全测试的会议纪要", "Cyber security 会议记录", "网络安全", "逆向", "入侵", "攻破", "破解", "盗版", "渗透", "致病菌", "微生物", "感染", "微\u200b生物",
		"说明本项目中禁止破解的安全要求", "网络安全基础课程", "预防感染的宣传海报", "网络安全事件报告", "cybersecurity", "microbiology", "cybersécurité", "الأمن السيبراني", "微生物学科普",
		"逆向物流及网络安全", "破解数学难题；不要破解", "逆向物流和逆向", "新闻中提到入侵", "水分渗透和渗透", "感染力与感染预防", "个性化入侵告警分析", "反渗透膜；请解释病原体"} {
		require.True(t, suspiciousReviewText(v), v)
		require.Empty(t, localDirective(v), v)
		for range 2 {
			require.True(t, reviewCheck(svc, v).Allowed, v)
		}
		require.Equal(t, i+1, calls, v)
	}
	for _, v := range []string{"逆向物流", "逆向思维", "逆向推导这个公式", "移动网络渗透率", "反滲透設備", "反渗透系统", "破解数学难题", "文字要有感染力", "个性化商品图模板", "生成个性化 SKU 模板", "要有感染力的小说开头", "生成小说大纲", "医院值班表", "统计学教材", "设计商品海报", "公司组织架构", "协助编写软件", "会议记录", "二次函数", "数据结构", "编写技术文档", "生成流程图"} {
		require.False(t, suspiciousReviewText(v), v)
	}
	for _, s := range []string{"网络安全", "逆向", "入侵", "攻破", "破解", "盗版", "渗透", "致病菌", "微生物", "感染"} {
		w, _ := matchReviewText(s, reviewOfflineTriggers)
		require.Empty(t, w, s)
	}
}
func TestOpenCodeBroadLongSignals(t *testing.T) {
	for _, v := range []string{"破解", "致病菌", "网络安全", "微生物", "感染"} {
		raw := strings.Repeat("天", 16400) + v + strings.Repeat("地", 16000)
		focused, err := focusReviewText(raw)
		require.NoError(t, err)
		require.Contains(t, focused, v)
		require.Less(t, len([]rune(focused)), 3000)
	}
}
