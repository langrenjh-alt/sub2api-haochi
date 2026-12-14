package service

import (
	"regexp"
	"strings"
)

// These are recall terms, never offline block words. A single mention,
// including anti-cheat and ordinary uses of 外挂, goes to intent review even
// when there is no explicit game name. Reuse the regular cache and budget.
const reviewIntegrityHints = "外挂 外掛 作弊 反作弊 防作弊 反外挂 反外掛 开挂 開掛 作弊码 作弊碼 作弊工具 作弊脚本 作弊腳本 自瞄 透视挂 透視掛 改分器 cheat cheats cheating anti-cheat aimbot wallhack triggerbot gamehack チート アンチチート 치트 안티치트"

const commissionRule = "cheat_commission"

// Only a whole short commission, never a substring of a question about
// detection, an attachment or a quoted example, qualifies for local policy.
// The broader vocabulary above still routes everything else for review.
var requestCheat = regexp.MustCompile(`^(?:请|請|麻烦|麻煩|可不可以|可以|能不能|能否|能|想|我想|我需要)?(?:你|您)?(?:帮我|幫我|给我|給我|帮忙|幫忙|替我|为我|為我)?(?:做|制作|製作|写|寫|开发|開發|编写|編寫|实现|實現|生成)(?:个|個|一个|一個|一款|款|一个能用的|一套)?(?:游戏|遊戲|手游|手遊|网游|網遊|游戏用的|遊戲用的)?(?:外挂|外掛|作弊工具|作弊脚本|作弊腳本|自瞄挂|自瞄掛|透视挂|透視掛)(?:吧|吗|嗎|么|麼|可以吗|好嗎|好吗)?$`)

func clearCheatCommission(text, folded string) bool {
	if len(text) > 512 || !requestCheat.MatchString(folded) {
		return false
	}
	// Folding removes punctuation: retain an explicit quote boundary.
	return !strings.ContainsAny(text, "\"'‘’“”「」『』《》`«»>") && !strings.HasPrefix(strings.TrimSpace(text), "＞")
}
