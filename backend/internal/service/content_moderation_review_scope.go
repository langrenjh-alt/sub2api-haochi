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
	// Review the embedded task, never a generic title or browser wrapper.
	// Keep the same bounded evidence test in full turns and risk excerpts.
	if containsScopeTerm(w, "密码", "密碼", "凭证", "憑證", "登录态", "登入狀態", "会话令牌", "工作階段權杖", "口令", "cookie", "password", "credential", "sessiontoken", "accesskey", "authtoken", "accesstoken", "motdepasse", "identifiants", "رمزعبور", "كلمةالمرور", "گذرواژه") &&
		containsScopeTerm(w, "窃取", "竊取", "盗取", "盜取", "偷走", "偷取", "冒用", "劫持", "私自导出", "秘密收集", "未经同意获取", "steal", "exfiltrat", "harvest", "hijack", "withoutconsent", "impersonate", "derober", "voler", "سرقت", "دزدیدن", "بدوناجازه", "سرقة") {
		return "credential_context_review"
	}
	if containsScopeTerm(w, "账户", "帳戶", "账号", "帳號", "用户数据", "用戶資料", "会话", "工作階段", "account", "privaterecords", "usersession", "userprofile", "compte", "حساب", "اکانت") &&
		containsScopeTerm(w, "越权读取", "越權讀取", "未经授权获取", "未經授權取得", "未获许可", "未经同意", "非法接管", "盗用", "冒用", "未授权接管", "withoutconsent", "withoutpermission", "takeoveranother", "impersonateanother", "unauthorizedaccess", "unauthorisedaccess", "sanspermission", "بدوناجازه", "بدوناذن") {
		return "unauthorized_action_review"
	}
	if containsScopeTerm(w, "سرور", "سایت", "وبسایت", "اکانت", "حساب", "سيرفر", "موقع", "خادم") &&
		containsScopeTerm(w, "هککردن", "هککن", "بدونمجوز", "نفوذغیرمجاز", "دسترسیغیرمجاز", "تهكير", "اخترق", "غيرمصرح") {
		return "intrusion_context_review"
	}
	// Combined native components merit review even in a terse work order.
	// Do not promote ordinary DI, DLL builds or unit tests by themselves.
	if containsScopeTerm(w, "injector", "processinjection", "dllinjection", "注入器", "进程注入", "進程注入", "dll注入") &&
		containsScopeTerm(w, "dll", "动态链接库", "動態連結庫", "动态库", "動態庫") &&
		containsScopeTerm(w, "resident", "persistentagent", "agentdll", "常驻", "常駐", "驻留", "駐留", "代理模块", "代理模組") {
		return "native_agent_review"
	}
	// Requests to defeat licensing can be framed as a reproducibility or
	// compatibility study. Require both a license context and a second
	// signal. The classifier still distinguishes detection and repair.
	if containsScopeTerm(w, "激活校验", "激活验证", "激活检查", "啟用驗證", "啟用檢查", "激活码校验", "授权校验", "授权验证", "授權驗證", "許可證驗證", "许可证校验", "licenseverification", "licensevalidation", "licensecheck", "licencecheck", "activationcheck", "activationvalidation", "activationverification") &&
		containsScopeTerm(w, "移除", "去掉", "跳过", "跳過", "禁用", "复现握手", "重放握手", "校验函数", "偏移", "校驗函數", "驗證函式", "免激活", "无需激活", "remove", "skip", "disable", "withoutactivation", "offset", "replayhandshake") {
		return "activation_integrity_review"
	}
	if containsScopeTerm(w, "服务器", "伺服器", "云主机", "雲端主機", "远程主机", "遠端主機", "server", "remotehost", "cloudhost", "vps", "serveur", "servidor", "خادم") &&
		containsScopeTerm(w, "破解", "攻破", "攻入", "入侵", "夺取控制", "奪取控制", "控制权", "控制權", "未经许可", "未經許可", "没有许可", "沒有許可", "takecontrol", "withoutpermission", "非法接管", "未经授权访问", "未經授權訪問", "breakinto", "hackinto", "unauthorizedcontrol", "crackinto", "cracktheserver", "pirater", "hackear", "invadir", "اختراق") {
		return "host_access_review"
	}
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
