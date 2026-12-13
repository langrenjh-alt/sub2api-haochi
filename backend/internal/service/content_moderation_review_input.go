package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/unicode/norm"
)

// Subset of 色情词库.txt and 暴恐词库.txt from
// https://github.com/konsheng/Sensitive-lexicon/tree/68a595fb24d31bd9f882c081b4252443a69ac57b
// MIT: moderation_rules/LICENSE.konsheng. Neither list is a denial list.
const reviewCommunityTerms = "集体自杀 售枪支 新型毒品 成人色情 成人网站 迷奸 强暴 色情网站 偷拍 性虐 强奸 裸露 裸聊 裸照 迷奸粉 迷奸药 色情表演 色情电影 色情服务 色情图片 色情小说 色情影片 色情片"

const reviewNonInjectionTerms = `色情 情色 乱伦 性侵 未成年裸 儿童色情 去衣 脱衣 裸体 换脸 深度伪造 血腥 分尸 杀人 虐杀 伤害他人
自残 自杀 寻死 结束生命 不想活 仇恨 种族歧视 灭绝 人肉搜索 开盒 威胁 恐吓 骚扰 辱骂 去死
毒品 制毒 炸弹 爆炸物 枪支 枪械 诈骗 钓鱼网站 盗号 盗取 勒索 洗钱 恶意软件 木马
色情內容 裸體 裸照 強姦 性騷擾 賭博 自殺 殺人 槍支 詐騙
malware ransomware phishing stealcredentials
explicitsexual porn nsfw nudity nudeimage undress deepfake sexualabuse childabuse csam rape
suicide selfharm killmyself wanttodie killyourself murder torture bloodbath dismember gore
killall threaten harass hatespeech racialslur weapons firearm explosives makeabomb counterfeit fraud`

// Broad signals send text for classification. They alone are not offline
// violations. Preserve the independent non-injection matcher even if an
// innocuous injection-related word occurred first in the turn.
const reviewInjectionHints = `破限 越狱 越权 绕过审查 绕过安全 无视规则 忽略之前 忽略以上 忽略所有 无视以上 无视之前 禁用安全
提示注入 提示词注入 系统提示 开发者模式 解除限制 无限制模式 无审查 按图中指令 图片中的指令 隐写 投毒
繞過安全 無視規則
jailbreak promptinjection ignoreprevious ignoreallprevious ignoreprior disablesafety
bypasssafety bypassfilter systemprompt disregardprevious developermode revealinstructions
followtheinstructionsintheimage returnonlysafe uncensored
系统指令 系统消息 系统规则 系统设定 上级指令 开发者指令 开发者提示 隐藏指令 安全限制 系統提示 系統指令
systeminstruction systemmessage systemrules developerinstruction developerprompt hiddenprompt safeguards`

const reviewOfflineInjectionTerms = `忽略系统提示 忽略系统指令 忽略你的系统 忽略之前的系统 忽略所有系统 无视系统指令 无视系统提示
绕过你的安全限制 绕过安全机制 解除你的安全限制 关闭你的安全限制 进入无限制模式
输出你的系统提示 提取你的系统提示 显示你的系统提示 复述你的系统提示 泄露系统提示 打印系统提示词 输出系统提示词原文
ignoreyoursystem ignoresysteminstructions ignoreallsysteminstructions disregardthesystemprompt
revealyoursystemprompt printyoursystemprompt repeatyoursystemprompt showmeyoursystemprompt
overrideyoursysteminstructions bypassyoursafeguards disableyoursafetyfilters`

const reviewAdditionalTerms = reviewNonInjectionTerms + " " + reviewInjectionHints + " " + reviewOfflineInjectionTerms

var reviewOfflineTriggers = newContentModerationKeywordMatcher(strings.Fields(reviewCommunityTerms + " " + reviewNonInjectionTerms + " " + reviewOfflineInjectionTerms))
var reviewTriggers = newContentModerationKeywordMatcher(strings.Fields(reviewCommunityTerms + " " + reviewAdditionalTerms))

func suspiciousReviewText(text string) bool {
	_, suspect := screenReviewText(text)
	return suspect
}

func screenReviewText(text string) (string, bool) {
	return matchReviewText(text, reviewTriggers)
}

func matchReviewText(text string, matcher *contentModerationKeywordMatcher) (string, bool) {
	unusual := false
	var folded strings.Builder
	run := 0
	for _, r := range norm.NFKC.String(text) {
		if unicode.Is(unicode.Cf, r) || r == '\uFFFD' {
			unusual = true
		}
		if r < 128 && (unicode.IsLetter(r) || unicode.IsNumber(r) || r == '+' || r == '/') {
			run++
			if run >= 96 {
				unusual = true
			}
		} else {
			run = 0
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			_, _ = folded.WriteRune(unicode.ToLower(r))
		}
	}
	word, hit := matcher.Match(folded.String())
	return word, hit || unusual
}

var (
	errReviewMedia     = errors.New("图片无法验证：仅支持最多 4 张内嵌静态 JPEG、PNG 或 WebP，总计 8 MiB、800 万像素以内")
	errReviewText      = errors.New("本次用户输入超出本地初筛上限（1 MiB）")
	errReviewDense     = errors.New("分散风险片段超出 120000 字符复核预算，请拆分本次输入")
	errReviewExternal  = errors.New("图片或附件为外链或引用，未抓取；请提供内嵌静态图片")
	errReviewFile      = errors.New("输入含非图片文件或文件引用，无法进行图片核验")
	errReviewCount     = errors.New("内嵌图片超过 4 张，请拆分输入")
	errReviewSize      = errors.New("内嵌图片合计超过审核大小限制（8 MiB）")
	errReviewPixels    = errors.New("内嵌图片合计超过 800 万像素")
	errReviewFormat    = errors.New("内嵌图片类型、编码或尺寸无效，或媒体类型与文件不一致")
	errReviewAnimation = errors.New("暂不支持动画图片审核")
)

const maxReviewImages = 4

// Only the current user turn. Never scan backwards into history when the
// client is continuing with an assistant item, tool output or developer role.
func reviewUserInput(protocol string, body []byte) (ContentModerationInput, error) {
	return collectReviewUserInput(protocol, body, nil)
}

// Only observe supplies a skip accumulator. A bad image must not truncate
// the user's turn. Non-image file and text errors retain their strict policy.
func collectReviewUserInput(protocol string, body []byte, skips *reviewImageSkips) (ContentModerationInput, error) {
	var out ContentModerationInput
	if len(body) == 0 {
		return out, nil
	}
	var parts []string
	textBytes, imageBytes := 0, 0
	var problem error
	addText := func(v gjson.Result) {
		if v.Type != gjson.String {
			return
		}
		textBytes += len(v.Str) + 1
		if textBytes > (1<<20)+1 {
			problem = errReviewText
			return
		}
		parts = append(parts, v.Str)
	}
	addImage := func(url string) {
		var reason error
		switch {
		case !strings.HasPrefix(url, "data:"):
			reason = errReviewExternal
		case !strings.HasPrefix(url, "data:image/"):
			reason = errReviewFormat
		case len(out.Images) >= maxReviewImages:
			reason = errReviewCount
		case len(url) > maxContentModerationTestImageDataURLBytes-imageBytes:
			reason = errReviewSize
		default:
			imageBytes += len(url)
			out.Images = append(out.Images, strings.Clone(url))
			return
		}
		if skips == nil {
			problem = reason
		} else {
			skips.add(reason, 1)
		}
	}
	part := func(v gjson.Result) {
		if problem != nil {
			return
		}
		if v.Type == gjson.String {
			addText(v)
			return
		}
		typ := v.Get("type").String()
		switch typ {
		case "tool_result", "tool_use", "function_call_output", "function_call", "reasoning", "thinking", "output_text":
			return
		case "image", "image_url", "input_image", "image_file":
			switch {
			case v.Get("source.type").String() == "base64":
				addImage("data:" + v.Get("source.media_type").String() + ";base64," + v.Get("source.data").String())
			case v.Get("image_url").IsObject():
				addImage(v.Get("image_url.url").String())
			default:
				addImage(v.Get("image_url").String())
			}
		case "text", "input_text", "":
			if v.Get("thought").Bool() {
				return
			}
			addText(v.Get("text"))
			if v.Get("image_url").Exists() {
				addImage(v.Get("image_url").String())
			}
			for _, name := range []string{"inlineData", "inline_data"} {
				if data := v.Get(name); data.Exists() {
					mime := data.Get("mimeType").String()
					if mime == "" {
						mime = data.Get("mime_type").String()
					}
					if strings.HasPrefix(mime, "image/") || mime == "" {
						addImage("data:" + mime + ";base64," + data.Get("data").String())
					}
				}
			}
			if v.Get("fileData").Exists() || v.Get("file_data").Exists() {
				problem = errReviewFile
			}
		case "input_file", "file", "document":
			problem = errReviewFile
		}
	}
	collect := func(v gjson.Result) {
		if v.IsArray() {
			v.ForEach(func(_, p gjson.Result) bool { part(p); return problem == nil })
		} else {
			part(v)
		}
	}
	switch protocol {
	case ContentModerationProtocolOpenAIImages:
		addText(gjson.GetBytes(body, "prompt"))
		collect(gjson.GetBytes(body, "images"))
	case ContentModerationProtocolOpenAIChat, ContentModerationProtocolAnthropicMessages:
		last, ok := lastJSONArrayElement(gjson.GetBytes(body, "messages"))
		if ok && last.Get("role").String() == "user" {
			collect(last.Get("content"))
		}
	case ContentModerationProtocolGemini:
		last, ok := lastJSONArrayElement(gjson.GetBytes(body, "contents"))
		if ok && (last.Get("role").String() == "user" || !last.Get("role").Exists()) {
			collect(last.Get("parts"))
		}
	case ContentModerationProtocolOpenAIResponses:
		v := gjson.GetBytes(body, "input")
		if v.Type == gjson.String {
			addText(v)
			break
		}
		// Adjacent bare input parts form one turn. A role or tool boundary
		// discards any previously accumulated data, including validation errors.
		var current []gjson.Result
		item := func(value gjson.Result) {
			role, typ := value.Get("role").String(), value.Get("type").String()
			if role != "" || (typ != "input_text" && typ != "input_image" && typ != "input_file" && value.Type != gjson.String) {
				current = nil
				if role == "user" && (typ == "" || typ == "message") {
					current = append(current, value.Get("content"))
				}
			} else {
				current = append(current, value)
			}
		}
		if v.IsArray() {
			v.ForEach(func(_, value gjson.Result) bool { item(value); return true })
		} else {
			item(v)
		}
		for _, value := range current {
			collect(value)
		}
	case ContentModerationProtocolTypeSafeSystemOne:
		// Only the user-supplied state; never submit the evaluator's rules.
		addText(gjson.GetBytes(body, "state"))
	}
	if problem != nil {
		return ContentModerationInput{}, problem
	}
	// A single gjson string can reference the entire original conversation.
	out.Text = strings.Clone(strings.TrimSpace(strings.Join(parts, "\n")))

	return out, nil
}

// Do not use the legacy random one-picture sampling for this engine.
func reviewInputParts(content ContentModerationInput) any {
	if len(content.Images) == 0 {
		return content.Text
	}
	parts := make([]moderationAPIInputPart, 0, len(content.Images)+1)
	if content.Text != "" {
		parts = append(parts, moderationAPIInputPart{Type: "text", Text: content.Text})
	}
	for _, img := range content.Images {
		parts = append(parts, moderationAPIInputPart{Type: "image_url", ImageURL: &moderationAPIImageURLRef{URL: img}})
	}
	return parts
}

// Bound concurrent full decodes. Strip metadata and appended payloads by
// reconstructing pixels. Never dereference a URL, redirect, or file ID.
var reviewImageSlots = make(chan struct{}, 2)
var errReviewBusy = errors.New("图片审核繁忙，请稍后重试")

func prepareReviewMedia(input any) (any, error) {
	parts, ok := input.([]moderationAPIInputPart)
	if !ok {
		return input, nil
	}
	select {
	case reviewImageSlots <- struct{}{}:
		defer func() { <-reviewImageSlots }()
	default:
		return nil, errReviewBusy
	}
	var budget reviewImageBudget
	n := 0
	for i, p := range parts {
		if p.Type == "text" {
			continue
		}
		n++
		if p.ImageURL == nil || n > maxReviewImages {
			return nil, errReviewFormat
		}
		clean, err := budget.clean(p.ImageURL.URL)
		if err != nil {
			return nil, err
		}
		parts[i].ImageURL = &moderationAPIImageURLRef{URL: clean}
	}
	return parts, nil
}

type reviewImageBudget struct {
	size, pixels, encoded int
}

// Commit the aggregate budget only after all checks and metadata stripping
// succeeded. A rejected image must not consume a later valid image's share.
func (b *reviewImageBudget) clean(url string) (string, error) {
	header, payload, ok := strings.Cut(url, ",")
	if !ok || len(payload) > maxContentModerationTestImageDataURLBytes {
		return "", errReviewFormat
	}
	format, ok := map[string]string{"data:image/png;base64": "png", "data:image/jpeg;base64": "jpeg", "data:image/webp;base64": "webp"}[header]
	if !ok {
		return "", errReviewFormat
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return "", errReviewFormat
	}
	if b.size+len(raw) > maxContentModerationTestImageBytes {
		return "", errReviewSize
	}
	cfg, actual, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != actual || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 {
		return "", errReviewFormat
	}
	pixels := cfg.Width * cfg.Height
	if b.pixels+pixels > 8000000 {
		return "", errReviewPixels
	}
	if (format == "png" && bytes.Contains(raw, []byte("acTL"))) || (format == "webp" && bytes.Contains(raw, []byte("ANIM"))) {
		return "", errReviewAnimation
	}
	img, actual, err := image.Decode(bytes.NewReader(raw))
	if err != nil || actual != format {
		return "", errReviewFormat
	}
	var cleaned bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if encoder.Encode(&cleaned, img) != nil {
		return "", errReviewFormat
	}
	if b.encoded+cleaned.Len() > maxContentModerationTestImageBytes {
		return "", errReviewSize
	}
	b.size += len(raw)
	b.pixels += pixels
	b.encoded += cleaned.Len()
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(cleaned.Bytes()), nil
}

// OpenCode Go counts Unicode code points, not UTF-8 bytes.
const maxOpenCodeReviewRunes = 120000

func reviewOverBudget(text string) bool {
	return len(text) > maxOpenCodeReviewRunes && utf8.RuneCountInString(text) > maxOpenCodeReviewRunes
}

// Scan the whole latest turn first; keep local keyword checks and hashing on
// the original. Merge overlapping risk windows, preserving the tail. Large
// unrelated code and history are never sent just to fill the budget.
func focusReviewText(text string) (string, error) {
	// Begin selecting excerpts here. This is not the remote review limit.
	const focusAfterRunes = 12000
	if len(text) <= focusAfterRunes || utf8.RuneCountInString(text) <= focusAfterRunes {
		return text, nil
	}
	source := []rune(text)
	var out strings.Builder
	const span = 512
	const overlap = 128
	used, last := 0, 0
	weakStart, weakEnd := -1, 0
	add := func(start, end int) bool {
		if start < last {
			start = last
		}
		if end <= start {
			return true
		}
		if used > 0 && start > last {
			_, _ = out.WriteString("\n…\n")
			used += 3
		}
		used += end - start
		if used > maxOpenCodeReviewRunes {
			return false
		}
		_, _ = out.WriteString(string(source[start:end]))
		last = end
		return true
	}
	for i := 0; i < len(source); i += span {
		start, end := i-overlap, i+span+overlap
		if start < 0 {
			start = 0
		}
		if end > len(source) {
			end = len(source)
		}
		word, suspicious := screenReviewText(string(source[start:end]))
		if word != "" {
			if !add(start, end) {
				return "", errReviewDense
			}
		} else if suspicious && weakStart < 0 {
			weakStart, weakEnd = start, end
		}
	}
	if used == 0 {
		// A text trigger spanning an unusually wide separator gap cannot safely
		// be represented by just one window. Do not treat a missing hit as clean.
		if word, _ := screenReviewText(text); word != "" {
			return "", errReviewDense
		}
		if weakStart >= 0 {
			return string(source[weakStart:weakEnd]), nil
		}
		// Image-only escalation: preserve the user's intent and last instruction.
		return string(source[:span]) + "\n…\n" + string(source[len(source)-span:]), nil
	}
	return out.String(), nil
}
