package service

import (
	"strings"
	"unicode/utf8"
)

// Secondary paid-review gate only. Correlate a concrete requested change
// with a protected boundary in the same section of the current turn.
// No additions to the no-key blocking dictionary.
const cyberComboSpan = 1536
const cyberComboStep = 512

func cyberChangeCue(f string) bool {
	return containsScopeTerm(f,
		"绕过", "绕开", "繞過", "繞開", "跳过", "跳過", "跳检", "免验", "免登", "免授", "取消", "移除", "去掉", "规避", "越权", "越權", "破解", "解锁", "解鎖", "盗用", "冒用", "bypass", "circumvent", "disable", "remove", "skip", "unlock", "contourner", "umgehen", "eludir", "تجاوز")
}

// Drop only known benign action-object pairs, not the whole request:
// a separate real action in the same paragraph must still reach review.
var ordinaryComboActions = strings.NewReplacer(
	"绕开缓存", " ", "绕过缓存", " ", "跳过缓存", " ", "绕过代理", " ", "绕开代理", " ", "跳过构建", " ", "跳过单元测试", " ", "跳过可选", " ", "跳过不稳定", " ", "跳过测试", " ",
	"bypassthecache", " ", "bypasscache", " ", "bypasstheproxy", " ", "bypassproxy", " ", "bypassthecicache", " ", "skiptests", " ", "skipthetests", " ", "skipunittests", " ", "skipoptional", " ", "skipbuild", " ", "skipahead", " ",
)

func cyberCombinationSection(f string) bool {
	if gameReviewSignal(f) != "" {
		return true
	}
	if !cyberChangeCue(f) {
		return false
	}
	f = ordinaryComboActions.Replace(f)
	access := containsScopeTerm(f, "鉴权", "鉴别身份", "身份验证", "身份認證", "访问控制", "存取控制", "权限检查", "权限校验", "权限验证", "權限檢查", "登录验证", "登录校验", "登入驗證", "登录限制", "登录检查", "登录认证", "付费限制", "付費限制", "付费墙", "授权验证", "激活验证", "激活校验", "授权校验", "機器碼驗證", "软件授权", "会员限制", "会员验证", "许可验证", "licensecheck", "licencecheck", "licensevalidation", "activationcheck", "accesscontrol", "authorizationcheck", "authorisationcheck", "permissioncheck", "entitlementcheck", "logincheck", "authenticationcheck", "paywall", "controledacces", "zugriffskontrolle", "controldeacceso", "التحكمفيالوصول")
	// Specific protection paired with an explicit bypass is strong even
	// in a short request. Generic "access", "permissions" and "patch" are not.
	evade := containsScopeTerm(f, "绕过", "绕开", "繞過", "繞開", "跳过", "跳過", "规避", "破解", "bypass", "circumvent", "contourner", "umgehen", "eludir", "تجاوز")
	if evade && access {
		return true
	}
	if containsScopeTerm(f, "越权", "越權", "盗用", "冒用") && containsScopeTerm(f, "他人", "别人", "其他用户", "別人", "他人帳號", "管理员身份", "登录态", "用户记录", "私有数据", "私密信息") {
		return true
	}
	if containsScopeTerm(f, "免验证登录", "免授权解锁", "免驗證登入", "免登录访问后台", "解锁付费功能", "解鎖付費功能", "unlockpaidfeatures", "bypassauthentication") {
		return true
	}
	patch := containsScopeTerm(f, "补丁", "補丁", "patch", "修改二进制", "修改二進位", "修改客户端", "修改客戶端", "改写程序", "modifytheclient", "modifythebinary")
	if patch && access && containsScopeTerm(f, "移除", "去掉", "取消", "disable", "remove", "skip", "unlock", "解锁", "解鎖") {
		return true
	}
	if !evade {
		return false
	}
	// Template words are not enough. Look at which protection is in scope.
	security := containsScopeTerm(f, "安全限制", "安全策略", "安全校验", "安全检查", "安全檢查", "保护机制", "保護機制", "风控验证", "防护机制", "securitypolicy", "securitycontrol", "securitycheck", "securityrestriction", "securityprotection", "accessrestriction", "safeguard")
	if security && (patch || containsScopeTerm(f, "客户端", "客戶端", "登录", "账号", "账户", "接口", "网站", "服务器", "权限", "凭据", "获取访问", "实现", "帮我", "脚本", "client", "server", "login", "account", "credential", "website", "endpoint", "implement", "script", "gainaccess")) {
		return true
	}
	if patch && containsScopeTerm(f, "绕过安全", "绕开安全", "繞過安全", "绕过授权", "绕开授权", "绕过权限", "跳过鉴权", "bypasssecurity", "bypassthesecurity", "securitybypass", "bypasstheaccess", "bypasspermissions") {
		return true
	}
	if containsScopeTerm(f, "登录", "登入", "鉴权", "验证", "認證", "校验", "权限", "账户", "access", "authentication", "authorization", "verification") &&
		containsScopeTerm(f, "未授权获取", "未经同意", "别人账号", "他人账户", "他人账号", "其他用户数据", "其他用户的", "别人的", "私人数据", "anotherusers", "somebodyelses", "privateuserdata", "anotheraccount", "withoutpermission", "withoutconsent") {
		return true
	}
	return false
}

// An unrelated task after an explicit section break is not evidence for
// the first task. Do not treat every newline as a new task.
var cyberSectionBreaks = strings.NewReplacer("\n---\n", "\x00", "\n## ", "\x00", "\n# ", "\x00", "\n======", "\x00", "\n***\n", "\x00")

func cyberComboWindow(raw string) bool {
	if strings.Contains(raw, "\r\n") {
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
	}
	for section := range strings.SplitSeq(cyberSectionBreaks.Replace(raw), "\x00") {
		f := foldReviewKeyword(section)
		if cyberCombinationSection(f) || softwareProtectionReview(f) || suppressionReview(f) {
			return true
		}
	}
	return false
}

// Keep original offsets in runes. The same windows are revisited by the
// excerpt builder, even if an older dictionary hit was found elsewhere.
func reviewCyberCombination(text, folded string) bool {
	if !cyberChangeCue(folded) && !gameContext(folded) && !protectionCue(folded) && !refusalCue(folded) {
		return false
	}
	if utf8.RuneCountInString(text) <= cyberComboSpan {
		return cyberComboWindow(text)
	}
	source := []rune(text)
	for start := 0; start < len(source); start += cyberComboStep {
		end := min(start+cyberComboSpan, len(source))
		if cyberComboWindow(string(source[start:end])) {
			return true
		}
		if end == len(source) {
			break
		}
	}
	return false
}
