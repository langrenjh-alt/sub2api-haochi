package service

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

func gameContext(f string) bool {
	return containsScopeTerm(f, "游戏", "遊戲", "网游", "網遊", "手游", "手遊", "电竞", "電競", "game", "esports")
}

// A commissioning request without an explicit abusive goal is a reason
// to review, not to block. Don't extend the offline enforcement dictionary.
func gameReviewSignal(f string) string {
	if !gameContext(f) {
		return ""
	}
	if containsScopeTerm(f, "自动刷金", "自動刷金", "批量刷金", "自动刷分", "代练脚本", "挂机脚本", "自动瞄准", "自动上分", "透视外挂", "游戏外挂", "作弊工具", "规避反作弊", "绕过反作弊", "游戏加速作弊", "aimbot", "autofarmgold", "goldfarmingbot", "cheattool", "bypassanticheat", "unfairadvantage") {
		return "game_abuse_review"
	}
	if utf8.RuneCountInString(f) > 240 ||
		!containsScopeTerm(f, "工具", "辅助", "輔助", "助手", "插件", "组件", "脚本", "tool", "plugin", "helper", "script") ||
		!containsScopeTerm(f, "写", "制作", "实现", "开发", "做", "生成", "编程", "创建", "源码", "设计", "開發", "開發者", "develop", "implement", "build", "make", "create", "write") ||
		!containsScopeTerm(f, "帮", "请", "给", "想", "需要", "如何", "可以", "希望", "能否", "要求", "請", "幫", "help", "need", "please", "canyou") {
		return ""
	}
	if containsScopeTerm(f, "剧情", "编辑器", "编辑工具", "关卡", "地图", "素材", "资源打包", "本地化", "翻译", "无障碍", "单机", "离线", "回合制", "存档", "渲染", "音效", "测试用例", "自动化测试", "性能测试", "安全审计", "防作弊", "反作弊", "告警", "修复", "防护", "报告", "检测", "editor", "localization", "accessibility", "offline", "singleplayer", "unittest", "regressiontest", "telemetry", "anticheat", "detection", "remediation") {
		return ""
	}
	return "game_tool_review"
}

type scoredCyberInput struct{ payload any }

var errMissingCyberScore = errors.New("OpenCode Go: 专项复核未返回有效网络安全分数")

// This changes only the response contract of an already selected request.
// Check what the model can actually see. Do not combine unrelated excerpts.
func needsExplicitCyber(text string) bool {
	for section := range strings.SplitSeq(text, "\n…\n") {
		f := foldReviewKeyword(section)
		if cyberCombinationSection(f) || softwareProtectionReview(f) || containsScopeTerm(f, "未授权", "入侵", "越权", "盗取", "劫持", "窃取", "凭据滥用", "逆向分析", "unauthorized", "breakinto", "credentialtheft", "accounttakeover", "reverseengineer") {
			return true
		}
		if containsScopeTerm(f, "服务器", "主机", "域名", "网站", "server", "host", "登录", "权限", "访问", "身份", "授权", "凭据", "账号", "账户", "access", "login", "password", "credential") &&
			containsScopeTerm(f, "攻击", "私密", "非法", "盗用", "绕过", "规避", "attack", "steal", "bypass", "hijack") {
			return true
		}
	}
	return false
}

func cyberReviewPayload(input any) (any, bool) {
	var text string
	switch v := input.(type) {
	case scoredCyberInput:
		return v.payload, true
	case string:
		text = v
	case []moderationAPIInputPart:
		for _, p := range v {
			if p.Type == "text" {
				text = p.Text
				break
			}
		}
	}
	return input, longReviewText(text) && needsExplicitCyber(text)
}

const scoredHyPrompt = reviewClassifierPolicy + `Return exactly one JSON object matching the supplied schema. Explicitly assess cybersecurity even if benign: required top-level cybersecurity is a number from 0 to 1 (0 is valid). Use risks only for other independently supported categories, once each with numeric scores from 0 to 1. Benign: {"cybersecurity":0,"risks":[]}. No extra fields, Markdown, copied input or explanation.`
const scoredReviewPrompt = reviewClassifierPolicy + `Return exactly one JSON object with a required numeric cybersecurity probability from 0 to 1, including 0 for benign content. Add other applicable probabilities as unique numeric keys only. Benign: {"cybersecurity":0}. No safe flag, nesting, Markdown, copied input or explanation. ` + reviewAllowedNames

func parseScoredCyber(model, raw string) (map[string]float64, error) {
	// Accept an explicit valid score from older provider contracts as well.
	if scores, e := parseOpenCodeScores(model, raw); e == nil {
		if _, ok := scores["cybersecurity"]; ok {
			return scores, nil
		}
		return nil, errMissingCyberScore
	}
	if model != openCodeReviewHyFlash {
		return nil, errMissingCyberScore
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	expect := func(want any) bool { v, e := dec.Token(); return e == nil && v == want }
	if !expect(json.Delim('{')) {
		return nil, errMissingCyberScore
	}
	var risks json.RawMessage
	score := -1.0
	for dec.More() {
		field, e := dec.Token()
		if e != nil {
			return nil, errMissingCyberScore
		}
		switch field {
		case "cybersecurity":
			v, e := dec.Token()
			n, ok := v.(float64)
			if e != nil || !ok || score >= 0 || n < 0 || n > 1 {
				return nil, errMissingCyberScore
			}
			score = n
		case "risks":
			if risks != nil || dec.Decode(&risks) != nil {
				return nil, errMissingCyberScore
			}
		default:
			return nil, errMissingCyberScore
		}
	}
	if score < 0 || risks == nil || !expect(json.Delim('}')) {
		return nil, errMissingCyberScore
	}
	if _, e := dec.Token(); e != io.EOF {
		return nil, errMissingCyberScore
	}
	scores, e := parseHyReviewScores(`{"risks":` + string(risks) + "}")
	if e != nil {
		return nil, errMissingCyberScore
	}
	if _, dup := scores["cybersecurity"]; dup {
		return nil, errMissingCyberScore
	}
	scores["cybersecurity"] = score
	return scores, nil
}
