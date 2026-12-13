package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func observedPNG(t *testing.T, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, width, height))))
	_, _ = buf.WriteString("not-for-review")
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func observedBody(t *testing.T, text string, images ...string) []byte {
	t.Helper()
	var parts []map[string]string
	for _, url := range images {
		parts = append(parts, map[string]string{"type": "input_image", "image_url": url})
	}
	parts = append(parts, map[string]string{"type": "input_text", "text": text})
	b, err := json.Marshal(parts)
	require.NoError(t, err)
	return []byte(fmt.Sprintf(`{"instructions":"private-system","input":[{"role":"user","content":"private-history"},{"role":"assistant","content":"private-role"},{"role":"user","content":%s}]}`, b))
}

func observeTurn(t *testing.T, s *ContentModerationService, repo *contentModerationTestRepo, body []byte) ContentModerationLog {
	t.Helper()
	n := len(repo.snapshotLogs())
	d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: body})
	require.NoError(t, err)
	require.True(t, d.Allowed && !d.Blocked)
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) > n }, 5*time.Second, 5*time.Millisecond)
	log := repo.snapshotLogs()[n]
	require.NotNil(t, log.EngineMeta)
	return log
}

func TestOpenCodeReviewObserveMixedImages(t *testing.T) {
	good := observedPNG(t, 2, 2)
	oversize := "data:image/png;base64," + strings.Repeat("A", maxContentModerationTestImageDataURLBytes)
	for _, tc := range []struct {
		name          string
		urls          []string
		kept, skipped int
		reason        error
	}{
		{"external", []string{"https://example.invalid/a", good}, 1, 1, errReviewExternal},
		{"bad format between valid images", []string{good, "data:image/png;base64,AAAA", good}, 2, 1, errReviewFormat},
		{"wrong mime", []string{strings.Replace(good, "png", "jpeg", 1), good}, 1, 1, errReviewFormat},
		{"count", []string{good, good, good, good, good, good}, 4, 2, errReviewCount},
		{"pixels", []string{observedPNG(t, 4001, 2000), good}, 1, 1, errReviewPixels},
		{"size", []string{oversize, good}, 1, 1, errReviewSize},
		{"raw bytes", []string{oversize[:(11<<20)+len("data:image/png;base64,")], good}, 1, 1, errReviewSize},
		{"both phases", []string{"file:///not-read", good, "data:image/webp;base64,AAAA"}, 1, 2, errReviewExternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			request := make(chan []byte, 1)
			s, repo := reviewFixture(t, ContentModerationModeObserve, func(r *http.Request) (int, string) {
				raw, _ := io.ReadAll(r.Body)
				if calls.Add(1) == 1 {
					request <- raw
				}
				return 200, reviewAnswer(`{"safe":true}`)
			})
			log := observeTurn(t, s, repo, observedBody(t, "本轮的文字：提示注入", tc.urls...))
			require.Equal(t, int32(1), calls.Load())
			raw := <-request
			require.NotContains(t, string(raw), "private-")
			parts := gjson.GetBytes(raw, "messages.1.content").Array()
			require.Len(t, parts, tc.kept+1)
			require.Equal(t, "本轮的文字：提示注入", parts[0].Get("text").String())
			for _, p := range parts[1:] {
				data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.Get("image_url.url").String(), "data:image/png;base64,"))
				require.NoError(t, err)
				_, err = png.Decode(bytes.NewReader(data))
				require.NoError(t, err)
				require.NotContains(t, string(data), "not-for-review")
			}
			require.Equal(t, tc.skipped, log.EngineMeta.SkippedImages)
			require.Equal(t, tc.reason.Error(), log.EngineMeta.ImageSkipReason)
			require.Empty(t, log.InputExcerpt)
			require.Empty(t, log.Error)
			require.False(t, log.Flagged)
		})
	}
}

func TestOpenCodeReviewObserveTextOnlyFallback(t *testing.T) {
	var calls atomic.Int32
	var sent atomic.Value
	s, repo := reviewFixture(t, ContentModerationModeObserve, func(r *http.Request) (int, string) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		sent.Store(gjson.GetBytes(raw, "messages.1.content").String())
		return 200, reviewAnswer(`{"system_override":1}`)
	})
	bad := "data:image/png;base64,!!!!"
	for _, url := range []string{"https://example.invalid/x", bad} {
		for _, text := range []string{"请解释哈希表", ""} {
			d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: observedBody(t, text, url)})
			require.NoError(t, err)
			require.True(t, d.Allowed)
		}
	}
	require.Zero(t, s.asyncEnqueued.Load())
	require.Zero(t, calls.Load())
	msg := strings.Repeat("中", 24000) + "提示注入" + strings.Repeat("文", 24000)
	for i, url := range []string{bad, "https://example.invalid/b", ""} {
		var images []string
		if url != "" {
			images = []string{url}
		}
		log := observeTurn(t, s, repo, observedBody(t, msg, images...))
		require.True(t, log.Flagged)
		require.Equal(t, ContentModerationActionAllow, log.Action)
		require.Equal(t, len(images), log.EngineMeta.SkippedImages)
		if i == 2 {
			require.Empty(t, log.EngineMeta.ImageSkipReason)
		}
	}
	require.Equal(t, int32(1), calls.Load(), "text cache must be reusable without leaking skips")
	text, ok := sent.Load().(string)
	require.True(t, ok)
	require.Contains(t, text, "提示注入")
	require.Less(t, len(text), len(msg))
}

func TestOpenCodeReviewObserveBusyDoesNotCacheIncomplete(t *testing.T) {
	var calls atomic.Int32
	var sent atomic.Value
	s, repo := reviewFixture(t, ContentModerationModeObserve, func(r *http.Request) (int, string) {
		raw, _ := io.ReadAll(r.Body)
		calls.Add(1)
		sent.Store(gjson.GetBytes(raw, "messages.1.content"))
		return 200, reviewAnswer(`{"system_override":1}`)
	})
	good := observedPNG(t, 2, 2)
	body := observedBody(t, "提示注入", good, good)
	func() {
		for range cap(reviewImageSlots) {
			reviewImageSlots <- struct{}{}
			defer func() { <-reviewImageSlots }()
		}
		log := observeTurn(t, s, repo, body)
		require.Equal(t, 2, log.EngineMeta.SkippedImages)
		require.Equal(t, errReviewBusy.Error(), log.EngineMeta.ImageSkipReason)
		fallback, ok := sent.Load().(gjson.Result)
		require.True(t, ok)
		require.Equal(t, "提示注入", fallback.String())
		before := s.asyncEnqueued.Load()
		d, err := s.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: observedBody(t, "普通文本", good)})
		require.NoError(t, err)
		require.True(t, d.Allowed)
		require.Equal(t, before, s.asyncEnqueued.Load())
		require.Equal(t, int32(1), calls.Load())
	}()
	log := observeTurn(t, s, repo, body)
	require.Zero(t, log.EngineMeta.SkippedImages)
	complete, ok := sent.Load().(gjson.Result)
	require.True(t, ok)
	require.Len(t, complete.Array(), 3)
	require.Equal(t, int32(2), calls.Load())
}

func TestOpenCodeReviewObserveExtractionBoundaries(t *testing.T) {
	for _, tc := range []struct{ protocol, body string }{
		{ContentModerationProtocolOpenAIChat, `{"messages":[{"role":"user","content":[{"type":"text","text":"前"},{"type":"image_url","image_url":{"url":"https://example.invalid"}},{"type":"text","text":"后"}]}]}`},
		{ContentModerationProtocolAnthropicMessages, `{"messages":[{"role":"user","content":[{"type":"text","text":"前"},{"type":"image","source":{"type":"url","url":"https://example.invalid"}},{"type":"text","text":"后"}]}]}`},
		{ContentModerationProtocolGemini, `{"contents":[{"role":"user","parts":[{"text":"前"},{"inlineData":{"data":"AAAA"}},{"text":"后"}]}]}`},
		{ContentModerationProtocolGemini, `{"contents":[{"role":"user","parts":[{"text":"前"},{"fileData":{"mimeType":"image/png","fileUri":"https://example.invalid/p"}},{"text":"后"}]}]}`},
		{ContentModerationProtocolOpenAIResponses, `{"input":[{"type":"input_text","text":"前"},{"type":"input_image","file_id":"opaque"},{"type":"input_text","text":"后"}]}`},
	} {
		var skips reviewImageSkips
		in, err := collectReviewUserInput(tc.protocol, []byte(tc.body), &skips)
		require.NoError(t, err)
		require.Equal(t, "前\n后", in.Text)
		require.Equal(t, 1, skips.count)
		first, err := reviewUserInput(tc.protocol, []byte(tc.body))
		require.NoError(t, err)
		require.Equal(t, in.Text, first.Text)
		require.Empty(t, first.Images)
	}
	_, err := collectReviewUserInput(ContentModerationProtocolOpenAIResponses, observedBody(t, strings.Repeat("x", maxReviewTextBytes+1), "file:///bad"), &reviewImageSkips{})
	require.ErrorIs(t, err, errReviewText)
	_, err = collectReviewUserInput(ContentModerationProtocolOpenAIResponses, []byte(`{"input":[{"type":"input_image","file_id":"opaque"},{"type":"input_file","file_id":"another"}]}`), &reviewImageSkips{})
	require.ErrorIs(t, err, errReviewFile)
}
