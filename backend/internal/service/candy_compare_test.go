package service

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestCandyFinalLine(t *testing.T) {
	for _, tc := range []struct{ in, status, reason string }{
		{"21", "pass", "candy_21"}, {"29", "fail", "candy_29"},
		{"上界 29\r\n**21**\r\n", "pass", "candy_21"},
		{"先算出 21\n最终答案为29个。", "fail", "candy_29"},
		{"$\\boxed{21}$", "pass", "candy_21"},
		{"121", "unknown", "candy_other"}, {"290", "unknown", "candy_other"},
		{"21 或 29", "unknown", "candy_format"}, {"29?", "unknown", "candy_format"},
		{"", "unknown", "candy_format"}, {"21}", "unknown", "candy_format"},
		{"21\n不确定", "unknown", "candy_format"}, {"20", "unknown", "candy_other"},
	} {
		v := candyScore(tc.in)
		require.Equal(t, tc.status, v.Status, tc.in)
		require.Equal(t, tc.reason, v.Reason, tc.in)
		require.Nil(t, v.Confidence)
	}
}
func TestCandyQuestionIndependent(t *testing.T) {
	a, b := candyBody(candyModel), candyBody(candyModel)
	require.NotEqual(t, a["prompt_cache_key"], b["prompt_cache_key"])
	require.Equal(t, false, a["store"])
	require.True(t, a["stream"].(bool))
	require.Empty(t, a["tools"])
	for _, k := range []string{"conversation", "previous_response_id"} {
		require.NotContains(t, a, k)
	}
	raw, _ := json.Marshal(a["input"])
	require.Contains(t, string(raw), "圆形 8 个、五角星形 4 个")
	require.NotContains(t, string(raw), "21")
	require.NotContains(t, string(raw), "29")
	t.Setenv("EAST_TEAM5X_CANDY_COMPARE", "")
	require.False(t, CandyCompareEnabled())
	t.Setenv("EAST_TEAM5X_CANDY_COMPARE", "1")
	require.True(t, CandyCompareEnabled())
}
func TestCandyRequiresCompletedStream(t *testing.T) {
	for _, last := range []string{"", "data: [DONE]\n", "data: {\"type\":\"response.failed\"}\n", "data: {\"type\":\"response.incomplete\"}\n"} {
		_, err := readFingerprintResponse(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"21\"}\n" + last))
		require.Error(t, err)
	}
}
