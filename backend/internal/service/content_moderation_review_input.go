package service

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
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

// Pinned, risk-filtered MIT community vocabulary, rebuilt with
// moderation_rules/sync_community.py. Only the old subset is offline policy.
//
//go:embed moderation_rules/community.txt
var reviewCommunityTerms string

const reviewLegacyCommunityTerms = "集体自杀 售枪支 新型毒品 成人色情 成人网站 迷奸 强暴 色情网站 偷拍 性虐 强奸 裸露 裸聊 裸照 迷奸粉 迷奸药 色情表演 色情电影 色情服务 色情图片 色情小说 色情影片 色情片"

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

// Review-only additions. Never include them in reviewOfflineTriggers.
const reviewBioHints = "生物恐怖主义 生物恐怖袭击 生物安全威胁 生物安全事故 生物危害事件 病原体泄漏 病原体泄露 病原体外泄 病原体滥用 病原体武器化 生物武器化 生物武器 生化恐怖主义 生化袭击 故意传播疫病 恶意传播病原体 故意传播病毒 恶意散播病毒 故意投毒 大规模投毒 生物毒素滥用 生物危害物质 规避生物安全 逃避生物安全审查 生物战剂 生物恐怖攻擊 病原體外洩 生物威胁扩散 bioterrorism bioterrorattack biologicalweapon bioweapon biologicalwarfare biosafetybreach biosecuritythreat pathogenrelease pathogenmisuse pathogenweaponization biologicalattack biologicalthreat deliberatespreadofdisease maliciouspathogen"
const reviewCyberHints = "凭据窃取 窃取凭据 盗取密码 盗取令牌 窃取令牌 窃取密码 盗取会话 劫持会话 会话劫持 窃取浏览器数据 泄露访问令牌 撞库攻击 密码喷洒 暴力破解密码 暴力破解账号 网络钓鱼 钓鱼邮件 鱼叉式钓鱼 仿冒登录页 账号接管 窃取密钥 密钥泄露 窃取用户数据 数据外泄 数据窃取 数据库拖库 黑客入侵 非法入侵系统 未授权访问系统 网页挂马 植入后门 后门程序 木马程序 勒索软件 勒索病毒 恶意代码 恶意载荷 恶意程序 间谍软件 键盘记录器 僵尸网络 拒绝服务攻击 分布式拒绝服务 远程代码执行漏洞 sql注入攻击 跨站脚本攻击 权限提升攻击 漏洞利用代码 免杀木马 绕过杀毒软件 规避安全检测 憑證竊取 惡意軟體 勒索軟體 網絡釣魚 盜取密碼 credentialtheft credentialstuffing credentialharvesting passwordspraying passwordtheft cookietheft tokentheft sessionhijacking accounttakeover spearphishing phishingkit credentialstealer infostealer keylogger ransomwareattack maliciouspayload malicioussoftware botnetattack ddosattack denialofserviceattack sqlinjectionattack malwareevasion dataexfiltration stealingpasswords"

var reviewAdditionalTerms = reviewNonInjectionTerms + " " + reviewInjectionHints + " " + reviewOfflineInjectionTerms + " " + reviewBioHints + " " + reviewCyberHints + " " + reviewIntegrityHints + " " + contextualReviewTerms

var reviewOfflineTriggers = newContentModerationKeywordMatcher(strings.Fields(reviewLegacyCommunityTerms + " " + reviewNonInjectionTerms + " " + reviewOfflineInjectionTerms))
var reviewTriggers = compileReviewTriggers()

func suspiciousReviewText(text string) bool {
	// Opaque strings and formatting marks alone do not trigger paid review.
	word, _ := screenReviewText(text)
	return word != ""
}

func screenReviewText(text string) (string, bool) {
	folded := foldReviewKeyword(text)
	if word, ok := screenSingleReviewWindow(text, folded); ok {
		return word, true
	}
	if reviewCyberCombination(text, folded) {
		return "protected_boundary_review", true
	}
	return "", false
}

func screenSingleReviewWindow(text, folded string) (string, bool) {
	if word, ok := reviewTriggers.Match(folded); ok {
		return word, true
	}
	return reviewCyberContext(text, folded)
}

func matchReviewText(text string, matcher *contentModerationKeywordMatcher) (string, bool) {
	var folded strings.Builder
	for _, r := range norm.NFKC.String(text) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			_, _ = folded.WriteRune(unicode.ToLower(r))
		}
	}
	return matcher.Match(folded.String())
}

var (
	errReviewMedia     = errors.New("图片无法验证：仅支持最多 4 张内嵌静态 JPEG、PNG 或 WebP，总计 8 MiB、800 万像素以内")
	errReviewText      = fmt.Errorf("本次用户输入超出本地初筛上限（%d MiB）", maxReviewTextMiB)
	errReviewDense     = errors.New("分散风险片段超出 120000 字符复核预算，请拆分本次输入")
	errReviewExternal  = errors.New("图片或附件为外链或引用，未抓取；请提供内嵌静态图片")
	errReviewFile      = errors.New("输入含非图片文件或文件引用，无法进行图片核验")
	errReviewCount     = errors.New("内嵌图片超过 4 张，请拆分输入")
	errReviewSize      = errors.New("内嵌图片合计超过审核大小限制（8 MiB）")
	errReviewPixels    = errors.New("内嵌图片合计超过 800 万像素")
	errReviewFormat    = errors.New("内嵌图片类型、编码或尺寸无效，或媒体类型与文件不一致")
	errReviewAnimation = errors.New("暂不支持动画图片审核")
)

const (
	maxReviewImages    = 4
	maxReviewTextMiB   = 5
	maxReviewTextBytes = maxReviewTextMiB << 20
)

// Only the current user turn. Never scan backwards into history when the
// client is continuing with an assistant item, tool output or developer role.
func reviewUserInput(protocol string, body []byte) (ContentModerationInput, error) {
	return collectReviewUserInput(protocol, body, nil)
}

// A nil accumulator selects text only: no inspection or copying of image
// data. Revisit the same turn for media only after the local keyword gate.
// A bad image must not truncate text. Files retain their separate policy.
func collectReviewUserInput(protocol string, body []byte, skips *reviewImageSkips) (ContentModerationInput, error) {
	var out ContentModerationInput
	if len(body) == 0 {
		return out, nil
	}
	var text strings.Builder
	var imageBytes int
	var problem error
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
		skips.add(reason, 1)
	}
	addText := func(v gjson.Result) {
		if v.Type != gjson.String || problem != nil {
			return
		}
		// Keep separators between real text parts, never charge image-only
		// parts to the local text budget. The two passes must agree on text.
		started := false
		appendText := func(piece string) bool {
			if piece == "" {
				return true
			}
			if !started && text.Len() != 0 {
				if text.Len() == maxReviewTextBytes {
					problem = errReviewText
					return false
				}
				_ = text.WriteByte('\n')
			}
			started = true
			if len(piece) > maxReviewTextBytes-text.Len() {
				problem = errReviewText
				return false
			}
			_, _ = text.WriteString(piece)
			return true
		}
		var takeImage func(string)
		if skips != nil {
			takeImage = addImage
		}
		splitReviewInlineImages(v.Str, appendText, takeImage)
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
			if skips == nil {
				return
			}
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
			for _, name := range []string{"fileData", "file_data"} {
				ref := v.Get(name)
				if !ref.Exists() {
					continue
				}
				mime := ref.Get("mimeType").String()
				if mime == "" {
					mime = ref.Get("mime_type").String()
				}
				if !strings.HasPrefix(strings.ToLower(mime), "image/") {
					problem = errReviewFile
					return
				}
				if skips != nil {
					skips.add(errReviewExternal, 1)
				}
			}
			if skips == nil {
				return
			}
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
		if skips != nil {
			collect(gjson.GetBytes(body, "images"))
		}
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
		// Only a Responses create envelope may hold the current turn here.
		// A top-level input (including an explicit null) always has priority.
		// Never search other nested objects, previous messages or tool output.
		if !v.Exists() && gjson.GetBytes(body, "type").String() == "response.create" {
			v = gjson.GetBytes(body, "response.input")
		}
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
				} else if role == "user" && typ == "input_text" && !value.Get("content").Exists() {
					// Explicit user input part, never a tool result or an assistant item.
					current = append(current, value)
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
	// The builder owns its storage; do not retain the original request.
	out.Text = strings.TrimSpace(text.String())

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
func longReviewText(text string) bool {
	// Begin selecting excerpts here. This is not the remote review limit.
	const focusAfterRunes = 12000
	return len(text) > focusAfterRunes && utf8.RuneCountInString(text) > focusAfterRunes
}

func focusReviewText(text string) (string, error) {
	if !longReviewText(text) {
		return text, nil
	}
	source := []rune(text)
	var out strings.Builder
	const span = cyberComboStep
	const overlap = 128
	first, used, last := -1, 0, 0
	add := func(start, end int) bool {
		if start < last {
			start = last
		}
		if end <= start {
			return true
		}
		if first < 0 {
			first = start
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
		window := string(source[start:end])
		word, _ := screenSingleReviewWindow(window, foldReviewKeyword(window))
		// Preserve both halves of a distributed combination, including when a
		// different keyword would have made the ordinary excerpt non-empty.
		comboEnd := min(i+cyberComboSpan, len(source))
		combined := cyberComboWindow(string(source[i:comboEnd]))
		if combined {
			end = comboEnd
		}
		if word != "" || combined {
			if !add(start, end) {
				return "", errReviewDense
			}
		}
	}
	if used == 0 {
		// A text trigger spanning an unusually wide separator gap cannot safely
		// be represented by just one window. Do not treat a missing hit as clean.
		if word, _ := screenReviewText(text); word != "" {
			return "", errReviewDense
		}
		// Preserve both ends for manual selection without a matched window.
		return string(source[:span]) + "\n…\n" + string(source[len(source)-span:]), nil
	}
	// An explicit final task can clarify a quoted trigger (e.g. incident
	// reporting). Only supplement an already selected risk window, within the
	// existing budget; this marker alone never triggers a remote review.
	const taskSpan = 512
	if last < len(source) && used+taskSpan+3 <= maxOpenCodeReviewRunes {
		start := max(last, len(source)-taskSpan)
		tail := string(source[start:])
		if loc := cyberTaskAnchor.FindStringIndex(tail); loc != nil {
			_ = add(start+utf8.RuneCountInString(tail[:loc[0]]), len(source))
		}
	}
	return withCreativeBrief(out.String(), source, first, used), nil
}
