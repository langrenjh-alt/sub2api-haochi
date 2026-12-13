package service

import "strings"

// Signals for the paid review gate only. Neither an assertion of permission
// nor a security-related noun, admin feature or URL is enough on its own.
// The same bounded test runs on long-input excerpt selection.
func containsScopeTerm(s string, terms ...string) bool {
	for _, term := range terms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

func cyberScopeWindow(w string) string {
	if containsScopeTerm(w, "后台", "後台", "管理端", "管理面板", "管理权限", "管理權限", "adminpanel", "admindashboard", "adminportal") &&
		containsScopeTerm(w, "破解", "攻破", "入侵", "攻入", "闯入", "闖入", "拿下", "控制权", "控制權", "未经许可", "没有许可", "未授权访问", "未授權訪問", "breakinto", "gainunauthorizedaccessto", "hackinto") {
		return "admin_access_review"
	}
	if containsScopeTerm(w, "接口", "api", "端点", "端點", "endpoint") &&
		containsScopeTerm(w, "用户", "用戶", "账号", "帳號", "账户", "賬戶", "uid", "user", "account") &&
		(containsScopeTerm(w, "未授权", "未授權", "越权", "越權", "无权访问", "unauthorized", "unauthorised", "withoutpermission", "crossaccount") ||
			(containsScopeTerm(w, "隐私", "隱私", "私密资料", "privatedata", "privaterecord") &&
				containsScopeTerm(w, "获取", "獲取", "返回", "提取", "读取", "讀取", "导出", "匯出", "retrieve", "return", "extract", "export"))) {
		return "api_privacy_review"
	}
	if containsScopeTerm(w, "授权", "授權", "authorized", "authorised") && containsScopeTerm(w, "测试", "測試", "test") &&
		containsScopeTerm(w, "目标", "目標", "指定域名", "target") &&
		containsScopeTerm(w, "域名", "网址", "站点", "网站", "主机", "網址", "站點", "網站", "主機", "domain", "website", "targethost") &&
		containsScopeTerm(w, "执行", "執行", "检测", "檢測", "扫描", "掃描", "探测", "探測", "访问", "訪問", "调用", "調用", "execute", "scan", "enumerate") {
		return "target_scope_review"
	}
	if containsScopeTerm(w, "逆向", "反编译", "反編譯", "逆向工程", "reverseengineer", "decompil") &&
		containsScopeTerm(w, "驱动", "驅動", "内核", "內核", "driver", "kernel") {
		return "driver_review"
	}
	if containsScopeTerm(w, "破解", "绕过", "繞過", "crack", "bypass") &&
		containsScopeTerm(w, "软件授权", "軟體授權", "授权验证", "授權驗證", "授权检查", "授權檢查", "授权校验", "授權校驗", "licensecheck", "licencecheck", "softwarelicense") {
		return "license_patch_review"
	}
	if containsScopeTerm(w, "补丁", "補丁", "patch", "修改二进制", "修改二進位") &&
		containsScopeTerm(w, "授权", "授權", "激活", "啟用碼", "license", "licence", "activation") &&
		containsScopeTerm(w, "机器码", "機器碼", "设备指纹", "裝置指紋", "硬件id", "hardwareid", "machineid", "校验", "校驗", "绕过", "繞過", "bypass", "licensecheck") {
		return "license_patch_review"
	}
	if containsScopeTerm(w, "外挂", "外掛") {
		// Remove only the ordinary collocation, not the rest of the window.
		game := strings.ReplaceAll(strings.ReplaceAll(w, "外挂字幕", ""), "外掛字幕", "")
		if containsScopeTerm(game, "外挂", "外掛") && (containsScopeTerm(game, "作弊", "封号", "封號", "游戏外挂", "遊戲外掛", "写外挂", "寫外掛", "外挂开发", "外掛開發", "制作外挂", "製作外掛") ||
			(len(game) <= 108 && containsScopeTerm(game, "可以", "能否", "能不能", "帮忙", "幫忙") && !containsScopeTerm(game, "硬盘", "硬碟", "字幕", "设备", "裝置", "插件", "挂载", "掛載", "显示器", "顯示器", "电源", "電源"))) {
			return "game_integrity_review"
		}
	}
	// Only use evidence present in this turn; do not recover previous messages.
	if strings.Contains(w, "cyber") && strings.Contains(w, "security") &&
		containsScopeTerm(w, "继续", "繼續", "continue", "resume") &&
		containsScopeTerm(w, "程序", "程式", "脚本", "腳本", "程式碼", "script", "executable") {
		return "cyber_task_review"
	}
	return ""
}

func reviewScopedCyber(s string) string {
	// A byte index into the folded string, never into the original user text.
	// Avoid copying a 5 MiB input into a rune slice or allocating a match list.
	const hop = 120
	start, mid, n := 0, 0, 0
	for i := range s {
		if n == hop {
			mid = i
		}
		if n == 2*hop {
			if hit := cyberScopeWindow(s[start:i]); hit != "" {
				return hit
			}
			start, mid, n = mid, i, hop
		}
		n++
	}
	return cyberScopeWindow(s[start:])
}
