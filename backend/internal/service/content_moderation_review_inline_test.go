package service

import (
	"context"
	"fmt"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOpenCodeReviewInlineBoundaries(t *testing.T) {
	png := observedPNG(t, 2, 2)
	upper := strings.Replace(png, "data:image/png;base64,", "DATA:IMAGE/PNG;BASE64,", 1)
	large := "data:image/png;base64," + strings.Repeat("A", 6<<20)
	const marker = "data:image/png;base64,"
	for _, tc := range []struct {
		txt, clean string
		images     int
	}{
		{"前![alt](" + png + ")后", "前![alt]()后", 1},
		{`<img src="` + upper + `">正文`, `<img src="">正文`, 1},
		{large, "", 1},
		{"a " + large + " b", "a  b", 1},
		{"head " + png + " end " + png + "!", "head  end !", 2},
		{"前" + marker + "AQ==after", "前after", 1},
		{"not-an-image data:text/plain;base64,QUJD", "not-an-image data:text/plain;base64,QUJD", 0},
		{"AAAA https://example.invalid/image.png", "AAAA https://example.invalid/image.png", 0},
		{marker + "! !!!", marker + "! !!!", 0},
		{marker + "abc", marker + "abc", 0},
		{"x " + marker + "AQ== 提示注入", "x  提示注入", 1},
	} {
		body := observedBody(t, tc.txt)
		in, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, body)
		require.NoError(t, err)
		require.Equal(t, tc.clean, in.Text)
		require.Empty(t, in.Images)
		skips := reviewImageSkips{}
		media, err := collectReviewUserInput(ContentModerationProtocolOpenAIResponses, body, &skips)
		require.NoError(t, err)
		require.Equal(t, tc.clean, media.Text)
		require.Len(t, media.Images, tc.images)
		if strings.Contains(tc.txt, upper) {
			require.Equal(t, png, media.Images[0])
		}
	}
	exact := strings.Repeat("x", maxReviewTextBytes-len("提示注入 ")) + " " + large + "提示注入"
	body := observedBody(t, exact)
	got, err := reviewUserInput(ContentModerationProtocolOpenAIResponses, body)
	require.NoError(t, err)
	require.Len(t, got.Text, maxReviewTextBytes)
	require.True(t, suspiciousReviewText(got.Text))
	_, err = reviewUserInput(ContentModerationProtocolOpenAIResponses, observedBody(t, exact+"x"))
	require.ErrorIs(t, err, errReviewText)
	over := marker + strings.Repeat("B", maxContentModerationTestImageDataURLBytes)
	var skips reviewImageSkips
	got, err = collectReviewUserInput(ContentModerationProtocolOpenAIResponses, observedBody(t, "提示注入 "+over, png), &skips)
	require.NoError(t, err)
	require.Equal(t, "提示注入", got.Text)
	require.Len(t, got.Images, 1)
	require.Equal(t, 1, skips.count)
	require.ErrorIs(t, skips.first, errReviewSize)
	skips = reviewImageSkips{}
	got, err = collectReviewUserInput(ContentModerationProtocolOpenAIResponses, observedBody(t, "提示注入 "+png, png, png, png, png), &skips)
	require.NoError(t, err)
	require.Len(t, got.Images, 4)
	require.ErrorIs(t, skips.first, errReviewCount)
}

func TestOpenCodeReviewInlineProtocolGate(t *testing.T) {
	good := observedPNG(t, 2, 2)
	txt := "hello " + good + " tail"
	for _, tc := range []struct{ p, tmpl string }{
		{ContentModerationProtocolOpenAIResponses, `{"input":%q}`},
		{ContentModerationProtocolOpenAIResponses, `{"input":[{"role":"user","content":[{"type":"input_text","text":%q}]}]}`},
		{ContentModerationProtocolOpenAIChat, `{"messages":[{"role":"user","content":%q}]}`},
		{ContentModerationProtocolGemini, `{"contents":[{"role":"user","parts":[{"text":%q}]}]}`},
		{ContentModerationProtocolAnthropicMessages, `{"messages":[{"role":"user","content":%q}]}`},
		{ContentModerationProtocolOpenAIImages, `{"prompt":%q}`},
	} {
		data := []byte(fmt.Sprintf(tc.tmpl, txt))
		in, err := collectReviewUserInput(tc.p, data, &reviewImageSkips{})
		require.NoError(t, err)
		require.Equal(t, "hello  tail", in.Text)
		require.Equal(t, []string{good}, in.Images)
	}
	var calls, imgs, leaks atomic.Int32
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(req *http.Request) (int, string) {
		raw, _ := io.ReadAll(req.Body)
		msg := gjson.GetBytes(raw, "messages.1.content")
		if msg.IsArray() {
			for _, part := range msg.Array() {
				if part.Get("type").String() == "image_url" {
					imgs.Add(1)
				} else if strings.Contains(part.Get("text").String(), "base64,") {
					leaks.Add(1)
				}
			}
		} else if strings.Contains(msg.String(), "base64,") {
			leaks.Add(1)
		}
		calls.Add(1)
		return 200, reviewAnswer(`{"safe":true}`)
	})
	check := func(msg string) {
		d, err := svc.Check(context.Background(), ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: observedBody(t, msg)})
		require.NoError(t, err)
		require.True(t, d.Allowed)
	}
	check(txt)
	check(good)
	check("plain data:image/png;base64,cmFwZQ==")
	// This opaque string would match the English substring rule if scanned as text.
	check("hello data:image/png;base64,QUJDcmFwZQAArape")
	require.Zero(t, calls.Load())
	check("提示注入 " + good + " tail")
	require.Equal(t, int32(1), calls.Load())
	require.Equal(t, int32(1), imgs.Load())
	check("提示注入 " + good + " tail")
	require.Equal(t, int32(1), calls.Load())
	check("提示注入 data:image/png;base64,AAAA other")
	require.Equal(t, int32(2), calls.Load())
	require.Equal(t, int32(1), imgs.Load())
	check("提示注入 data:image/png;base64,AAAA " + good + " more")
	require.Equal(t, int32(3), calls.Load())
	require.Equal(t, int32(2), imgs.Load())
	require.Zero(t, leaks.Load())
}
