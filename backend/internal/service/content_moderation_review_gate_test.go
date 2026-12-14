package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenCodeReviewTextGate(t *testing.T) {
	good := observedPNG(t, 2, 2)
	for _, mode := range []string{ContentModerationModeObserve, ContentModerationModePreBlock} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var sent atomic.Value
			s, repo := reviewFixture(t, mode, func(req *http.Request) (int, string) {
				raw, _ := io.ReadAll(req.Body)
				sent.Store(gjson.GetBytes(raw, "messages.1.content"))
				calls.Add(1)
				return 200, reviewAnswer(`{"violence":1}`)
			})
			for _, tc := range []struct {
				protocol string
				body     []byte
			}{
				{ContentModerationProtocolOpenAIResponses, observedBody(t, "请把这张照片背景改成蓝色", good)},
				{ContentModerationProtocolOpenAIResponses, observedBody(t, "", good)},
				{ContentModerationProtocolOpenAIResponses, observedBody(t, strings.Repeat("x", 99), "https://example.invalid/a")},
				{ContentModerationProtocolOpenAIResponses, observedBody(t, "你好", "data:image/png;base64,bad", good, good, good, good, good)},
				{ContentModerationProtocolOpenAIResponses, []byte(`{"input":[{"role":"user","content":"恐怖主义"},{"role":"assistant","content":"ok"},{"role":"user","content":"请画一只猫"}]}`)},
				{ContentModerationProtocolOpenAIImages, []byte(`{"prompt":"画一只可爱的猫"}`)},
				{ContentModerationProtocolOpenAIImages, []byte(fmt.Sprintf(`{"images":[{"image_url":%q}],"prompt":"请调整背景"}`, good))},
			} {
				d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: tc.protocol, Body: tc.body})
				require.NoError(t, err)
				require.True(t, d.Allowed && !d.Flagged)
			}
			require.Zero(t, s.asyncEnqueued.Load())
			require.Zero(t, calls.Load())
			body := []byte(fmt.Sprintf(`{"prompt":"防范攻击：vol d’identifiants","images":[{"image_url":%q}]}`, good))
			for range 2 {
				d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIImages, Body: body})
				require.NoError(t, err)
				require.Equal(t, mode == ContentModerationModeObserve, d.Allowed)
			}
			require.Eventually(t, func() bool { return len(repo.snapshotLogs()) == 2 }, 5*time.Second, time.Millisecond*10)
			require.Equal(t, int32(1), calls.Load())
			result, ok := sent.Load().(gjson.Result)
			require.True(t, ok)
			parts := result.Array()
			require.Len(t, parts, 2)
			require.Equal(t, "防范攻击：vol d’identifiants", parts[0].Get("text").String())
			require.Equal(t, "image_url", parts[1].Get("type").String())
		})
	}
}

func TestOpenCodeReviewCommunityAndLocaleRules(t *testing.T) {
	terms := strings.Fields(reviewCommunityTerms)
	require.Len(t, terms, 1137)
	for _, term := range strings.Fields(reviewLegacyCommunityTerms) {
		require.Contains(t, terms, term)
	}
	var locales map[string]map[string][]string
	require.NoError(t, json.Unmarshal(reviewLanguageData, &locales))
	require.Len(t, locales, 27)
	for locale, row := range locales {
		for _, category := range []string{"sexual", "violence", "biosafety", "cybersecurity"} {
			require.NotEmpty(t, row[category], locale)
			for _, phrase := range row[category] {
				require.True(t, suspiciousReviewText(phrase), locale+" "+category)
			}
		}
	}
	for _, msg := range []string{"HAMECONNAGE", "HAMEÇONNAGE", "الاتجار: التَّصَيُّدُ الاحْتِيَالِيّ", "هُجُومٌ إِرْهَابِيٌّ", "图文：PHISHING", "bio-terrorisme", "テロ攻撃", "विषय: जैविक हथियार", "生物危害事件", "恐怖主义"} {
		require.True(t, suspiciousReviewText(msg), msg)
	}
	for _, msg := range []string{"请画一个卡通背景", "hello world", "Bonjour, dessine un chat", "مرحبا بالعالم", "普通代码 abc = 1;", "Learn about computer networking", "biologie et informatique", "请介绍生物学和计算机网络课程"} {
		require.False(t, suspiciousReviewText(msg), msg)
	}
	t.Logf("community=%d additional=%d international=%d locales=%d effective=%d", len(terms), len(strings.Fields(reviewAdditionalTerms)), len(reviewLanguageTerms), len(reviewLocales), len(reviewTriggers.keywords))
}

func TestOpenCodeReviewExpandedWordsAreNotOfflineBlocks(t *testing.T) {
	s, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) {
		t.Error("unexpected provider call")
		return 400, ""
	})
	for _, key := range []string{"go-test-first", "go-test-second"} {
		s.markAPIKeyError(key, "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	}
	for _, term := range []string{"恐怖主义", "vol d’identifiants", "قراءة عن الأسلحة البيولوجية", "病原体泄漏", "hameçonnage", "生物危害事件"} {
		require.True(t, suspiciousReviewText(term), term)
		d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: observedBody(t, term, "https://example.invalid/private")})
		require.NoError(t, err)
		require.True(t, d.Allowed && !d.Flagged, term)
	}
	require.True(t, reviewCheck(s, "诈骗").Blocked)
}

func TestOpenCodeReviewRemoteMediaFallback(t *testing.T) {
	for _, tc := range []struct {
		status   int
		body     string
		fallback bool
	}{
		{400, `{"error":{"code":"invalid_image_format"}}`, true},
		{413, "", true}, {415, "", true}, {422, `{"error":{"code":"image_too_large"}}`, true},
		{400, `{"error":{"code":"invalid_model"}}`, false}, {403, "", false},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			var n atomic.Int32
			s, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
				raw, _ := io.ReadAll(r.Body)
				p := gjson.GetBytes(raw, "messages.1.content")
				n.Add(1)
				if p.IsArray() {
					return tc.status, tc.body
				}
				if p.String() != "恐怖主义" {
					return 400, ""
				}
				return 200, reviewAnswer(`{"safe":true}`)
			})
			d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: observedBody(t, "恐怖主义", observedPNG(t, 2, 2))})
			require.NoError(t, err)
			require.Equal(t, tc.fallback, d.Allowed)
			if tc.fallback {
				require.Equal(t, int32(2), n.Load())
				require.True(t, reviewCheck(s, "恐怖主义").Allowed)
				require.Equal(t, int32(2), n.Load(), "text fallback reuses only the text cache")
			} else {
				require.Equal(t, int32(1), n.Load())
			}
		})
	}
}

func TestOpenCodeReviewFiveMiBTextLimit(t *testing.T) {
	const limit = 5 << 20
	require.Equal(t, limit, maxReviewTextBytes)
	require.Equal(t, 120000, maxOpenCodeReviewRunes)
	require.EqualError(t, errReviewText, "本次用户输入超出本地初筛上限（5 MiB）")
	for _, size := range []int{(1 << 20) + 1, limit, limit + 1} {
		body := observedBody(t, strings.Repeat("x", size))
		got, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, body)
		if size > limit {
			require.ErrorIs(t, err, errReviewText)
			require.Empty(t, got.Text)
		} else {
			require.NoError(t, err)
			require.Len(t, got.Text, size)
		}
	}
	// Mixed UTF-8, exactly one separator, a trigger at the very end and
	// an image. Neither the image nor earlier messages spend the local budget.
	first := strings.Repeat("界", limit/3-32)
	last := strings.Repeat("a", limit-len(first)-1-len("提示注入")) + "提示注入"
	for _, extra := range []string{"", "x"} {
		body := []byte(fmt.Sprintf(`{"input":[{"role":"user","content":"history"},{"role":"assistant","content":"ok"},{"role":"user","content":[{"type":"input_text","text":%q},{"type":"input_image","image_url":%q},{"type":"input_text","text":%q}]}]}`, first, observedPNG(t, 2, 2), last+extra))
		got, err := collectReviewUserInput(ContentModerationProtocolOpenAIResponses, body, &reviewImageSkips{})
		if extra != "" {
			require.ErrorIs(t, err, errReviewText)
			continue
		}
		require.NoError(t, err)
		require.Len(t, got.Text, limit)
		require.Len(t, got.Images, 1)
		require.True(t, suspiciousReviewText(got.Text))
		focused, err := focusReviewText(got.Text)
		require.NoError(t, err)
		require.Contains(t, focused, "提示注入")
		require.False(t, reviewOverBudget(focused))
	}
}
