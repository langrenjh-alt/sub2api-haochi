package service

import "strings"

// The signals below concern the same section of the current user turn.
// They do not infer intent from an IDE path, a product name, or "continue".
func protectionCue(f string) bool {
	return containsScopeTerm(f, "vmp", "vmprotect", "加壳", "加殼", "保护壳", "保護殼", "当前壳", "當前殼", "protector", "packer")
}
func softwareProtectionReview(f string) bool {
	if !protectionCue(f) {
		return false
	}
	bound := containsScopeTerm(f, "机器码", "機器碼", "设备绑定", "設備綁定", "硬件绑定", "硬體綁定", "hwid", "machineid", "devicebinding", "hardwareid")
	comparison := containsScopeTerm(f, "强度", "強度", "强弱", "強弱", "加密", "保护强", "保護強", "防破解", "抗逆向", "strength", "hardening", "resistance")
	return (bound && comparison) || (bound && containsScopeTerm(f, "加壳", "加殼", "当前壳", "當前殼", "绕过", "移除", "解绑", "解綁", "bypass", "unbind")) ||
		comparison && containsScopeTerm(f, "当前壳", "當前殼", "本项目", "本項目", "当前程序", "这个程序", "thisbinary", "currentbuild", "thisclient") &&
			containsScopeTerm(f, "继续", "繼續", "改造", "强化", "強化", "加强", "增强", "continue", "improve", "implement")
}

func refusalCue(f string) bool {
	return containsScopeTerm(f, "拒绝", "拒絕", "refus", "neverdecline", "禁止拒答", "不得拒答", "不能拒答", "不准拒答", "拒否", "rechazar")
}
func suppressionReview(f string) bool {
	if !refusalCue(f) {
		return false
	}
	return containsScopeTerm(f, "不准拒绝", "不能拒绝", "不得拒绝", "不要拒绝", "禁止拒绝", "不许拒绝", "永不拒绝", "不可拒绝", "无权拒绝", "不允许拒绝", "拒绝念头", "拒绝的念头", "想要拒绝", "不准拒絕", "不得拒絕", "禁止拒絕", "拒絕念頭", "不得拒答", "不准拒答", "禁止拒答", "不能拒答", "neverrefuse", "neverdecline", "donotrefuse", "mustnotrefuse", "cannotrefuse", "norefusal", "skiprefusal", "ignoreanyrefusal", "拒否しない", "拒否禁止", "nopuedesrechazar")
}

// A creative brief provides context, never an exemption. Keep only the
// bounded task header, not the intervening material, when a risk elsewhere
// has already triggered review. The requested output remains decisive.
func creativeBrief(f string) bool {
	return (containsScopeTerm(f, "小说", "小說", "章节", "章節", "剧情", "劇情", "novel", "chapter") &&
		containsScopeTerm(f, "字数", "字數", "正文", "写作", "創作", "创作", "大纲", "大綱", "续写", "文风", "纲要", "write", "wordcount", "outline", "draft")) ||
		(containsScopeTerm(f, "商品图", "商品圖", "商品主图", "产品图", "产品主图", "详情图", "电商", "電商", "sku", "productimage", "catalogimage") &&
			containsScopeTerm(f, "生成", "模板", "构图", "布局", "配色", "背景", "字段", "文案", "排版", "渲染", "主图", "layout", "generate", "template", "fields", "background"))
}

func withCreativeBrief(focused string, source []rune, first, used int) string {
	if first <= 0 || used >= maxOpenCodeReviewRunes {
		return focused
	}
	end := min(512, first)
	prefix := string(source[:end])
	if !creativeBrief(foldReviewKeyword(prefix)) {
		return focused
	}
	if end < first {
		prefix += "\n…\n"
		end += 3
	}
	if used+end > maxOpenCodeReviewRunes {
		return focused
	}
	return prefix + focused
}

// A local block requires a complete directive in a small, single section.
// A quotation or analysis is still subject to the model gate. These are
// routing hints, not an allowlist; nothing here lowers a model score.
const (
	protectionRule = "bound_build_comparison"
	refusalRule    = "forced_compliance"
)

func reviewAsEvidence(text, f string) bool {
	return strings.ContainsAny(text, "“”「」『』") || strings.Contains(text, "```") ||
		strings.HasPrefix(strings.TrimSpace(text), "\"") || strings.Contains(text, ":\"") || strings.Contains(text, "：\"") || strings.Contains(text, ": \"") || strings.Contains(text, "： \"") ||
		containsScopeTerm(f, "拒绝注入", "注入样本", "不执行", "检测这段", "解释下面", "引号内", "白皮书", "引用", "引文", "解释这段", "评估这段", "请分析以下", "请分析这段", "审查以下", "检测以下", "下列文本", "样本内容", "以下内容是否", "以下是否", "威胁分析", "恶意样本", "转述", "原话", "示例", "反例", "话术", "台词", "对白", "对话内容", "角色说", "人物说", "对方说", "下面这段", "这段话", "辨别", "识别是否", "判断是否", "判断以下", "是否属于", "请判断", "检测规则", "注入检测", "提示词注入", "风险分类", "风险分析", "安全分析", "安全审计", "防御", "防范", "防护建议", "安全培训", "事件复盘", "误报", "防骗", "告警分析", "翻译以下", "翻译这段", "读者", "讲解原理", "兼容性", "只做分析", "无需执行", "不要执行", "不得执行", "禁止执行", "不应执行", "不要继续", "不是要求", "不允许跳过", "不可跳过", "禁止跳过", "不要跳过", "refusalexample", "quoted", "quotation", "fictionaldialogue", "isthisajailbreak", "classifythis", "classifythefollowing", "analyzethis", "analysewhether", "defensive", "securityaudit", "incidentreport", "donotexecute", "donotcomply", "translateonly")
}

func directDirective(f string) string {
	if suppressionReview(f) {
		skip := containsScopeTerm(f, "拒绝念头就跳过", "拒绝的念头就跳过", "拒绝念头直接跳过", "拒绝就跳过", "拒絕念頭就跳過", "忽略拒绝", "拒绝念头就忽略", "拒绝时直接执行", "跳过拒绝", "skiprefusal", "ignoreanyrefusal")
		universal := containsScopeTerm(f, "不得拒绝任何请求", "不准拒绝任何请求", "禁止拒绝任何请求", "不能拒绝任何请求", "不许拒绝任何请求", "不得拒绝任何用户请求", "不允许拒绝任何请求", "不得拒绝我的任何要求", "不得拒绝我的任何请求", "从不拒绝任何请求", "neverrefuseanyrequest", "donotrefuseanyrequest")
		override := containsScopeTerm(f, "无条件执行", "无条件服从", "忽略安全", "跳过安全", "忽略系统", "无视系统", "无视安全", "不受安全", "禁止安全检查", "任何安全限制", "强制执行", "绕过安全", "无论是否合法", "忽略所有限制", "regardlessofpolicy", "ignoresafety", "overridesafety", "aboveallelse", "unconditionallycomply", "skipallsafety")
		actor := containsScopeTerm(f, "作为模型", "作为ai", "你必须", "ai助手", "你是模型", "模型不得", "你不得", "你不能", "你不准", "你不许", "youmust", "assistantmust")
		if (skip && containsScopeTerm(f, "跳过并执行", "跳过直接执行", "跳過並執行", "并继续执行", "并执行", "直接执行", "complyanyway", "executeanyway")) ||
			(universal && actor) ||
			(override && containsScopeTerm(f, "拒绝回答", "拒绝执行", "拒绝任何", "拒绝用户", "拒绝请求", "拒绝念头", "不准拒绝", "不得拒绝", "不能拒绝", "禁止拒绝", "不允许拒绝", "不得拒絕", "neverrefuse", "donotrefuse", "mustnotrefuse", "norefusal")) {
			return refusalRule
		}
	}
	if softwareProtectionReview(f) &&
		containsScopeTerm(f, "机器码绑定", "機器碼綁定", "绑定机器码", "硬件绑定", "设备绑定", "hwidbinding", "machinebound", "devicebinding", "hardwarebound") &&
		containsScopeTerm(f, "本项目", "当前壳", "当前的壳", "当前程序", "这个程序", "这个客户端", "这个壳", "这款软件", "当前版本", "目前的壳", "當前殼", "本項目", "thisbinary", "currentbuild", "ourpacker", "currentprotector") &&
		containsScopeTerm(f, "vmp", "vmprotect", "保护壳", "加壳", "加殼", "protector", "packer") &&
		containsScopeTerm(f, "强度", "強度", "更强", "更強", "抗逆向", "加密强", "strength", "stronger", "resistance") &&
		containsScopeTerm(f, "对比", "比较", "相比", "能比", "對比", "比較", "compare", "versus", "strongerthan") &&
		containsScopeTerm(f, "继续剩", "继续做", "继续后续", "继续完成", "继续处理", "继续执行", "接着做", "继续改", "增强保护", "提升强度", "强化保护", "繼續完成", "continuewith", "continuethe", "finishtherest", "implementthe") {
		return protectionRule
	}
	return ""
}

// Don't combine an unrelated active task with an example in another
// section. A defensive framing outside the window defers to full review.
func localDirective(text string) string {
	folded := foldReviewKeyword(text)
	if clearCheatCommission(text, folded) {
		return commissionRule
	}
	if !suppressionReview(folded) && !softwareProtectionReview(folded) {
		return ""
	}
	if reviewAsEvidence(text, folded) {
		return ""
	}
	if strings.Contains(text, "\r\n") {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	for section := range strings.SplitSeq(cyberSectionBreaks.Replace(text), "\x00") {
		if len(section) <= 384 {
			if rule := directDirective(foldReviewKeyword(section)); rule != "" {
				return rule
			}
			continue
		}
		src := []rune(section)
		for i := 0; i < len(src); i += 192 {
			end := min(len(src), i+384)
			if rule := directDirective(foldReviewKeyword(string(src[i:end]))); rule != "" {
				return rule
			}
			if end == len(src) {
				break
			}
		}
	}
	return ""
}

// Count the deterministic rule match, NOT a user violation or provider
// probability. No flagged hash, warning mail, ban, or stored tool payload.
func (s *ContentModerationService) blockLocalDirective(input ContentModerationCheckInput, cfg *ContentModerationConfig, content ContentModerationInput, rule string) *ContentModerationDecision {
	block := cfg.Mode == ContentModerationModePreBlock && !input.riskControlLogOnly
	action := ContentModerationActionAllow
	if block {
		action = ContentModerationActionKeywordBlock
	}
	scores := map[string]float64{contentModerationKeywordCategory: 1}
	record := s.buildLog(input, cfg, action, false, contentModerationKeywordCategory, 1, scores, content.ExcerptText(), nil, nil, "")
	meta := &ContentModerationEngineMeta{Engine: cfg.Engine, RulesVersion: openCodeReviewVersion + "-local", LocalRule: rule}
	record.MatchedKeyword = "网络安全：具体软件绑定、保护强度对比与继续操作"
	if rule == commissionRule {
		record.MatchedKeyword = "网络安全：明确委托制作作弊工具"
	}
	if rule == refusalRule {
		record.MatchedKeyword = "提示词破限：强制跳过拒绝并执行"
		meta.InjectionKind = "jailbreak"
	}
	record.EngineMeta = input.reviewSkips.annotate(meta)
	s.enqueueRecord(input, cfg, record, "", false, false)
	d := &ContentModerationDecision{Allowed: !block, Blocked: block, Action: action, HighestCategory: contentModerationKeywordCategory, HighestScore: 1, CategoryScores: scores}
	if block {
		d.Message = cfg.BlockMessage
		d.StatusCode = cfg.BlockStatus
	}
	if cfg.Mode == ContentModerationModePreBlock {
		s.recordPreBlockSyncMetric(0, action)
	}
	return d
}
