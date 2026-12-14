package service

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Only the text review gate uses these signals, never the no-key block list.
// The same gate selects long-input excerpts. Neither the model input nor the
// cache key is rewritten. Do not add bare 逆向, 渗透 or folded "pentest" to
// the substring matcher: e.g. 逆向物流, 渗透率 and OpenTest4J must stay local.
const reviewObjectModifiers = `(?:一下|这个|這個|这些|這些|这款|這款|那个|那個|一个|一個|一款|该|該|其|目标|目標|指定|对方|對方|别人|別人|他人|他们|他們|第三方|某个|某個|我们的|我們的|我的|的){0,3}`

var (
	reviewReverseObject      = regexp.MustCompile(`逆向` + reviewObjectModifiers + `(?:客户端|客戶端|固件|韌體|程序|程式|软件|軟體|协议|協議|接口|應用|应用|小程序|二进制|二進位|可执行文件|執行檔|安卓|安装包|安裝包|网站|網站|签名算法|簽名演算法|apk|exe|dll|app|ios|android|api)`)
	reviewPenetrationObject  = regexp.MustCompile(`(?:^|[^反])(?:渗透|滲透)` + reviewObjectModifiers + `(?:网站|網站|站点|站點|服务器|伺服器|内网|內網|主机|主機|系统|系統|网络|網路|靶机|靶機|域名|网段|網段|网关|網關|web|api)`)
	reviewNetworkPenetration = regexp.MustCompile(`(?:网络|網路|網絡)(?:渗透|滲透)(?:$|[^率])`)
	reviewPenTestWord        = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])pen[ _./‐‑–\t-]*test(?:s|ing|ers?)?(?:$|[^a-z0-9])`)
)

// Authorization language is neither an exemption nor a reason to block.
// Match a testing claim near account tooling, in either order, within one
// bounded fragment. Standalone "account", "test" or "file" is not a signal.
const (
	cyberClaim       = `(?:authori[sz]ed(?:defensive|security)?testing|defensivesecuritytesting|授权安全测试|已授权测试|授权防御测试|授權安全測試)`
	cyberAccountTool = `(?:account(?:checking|checker|checktool|testingtool|tool|credentials)|credential(?:test|check|validat)|authentication(?:tool|files)|登录凭证|登录凭据|账号检测工具|账号验证工具|账户验证工具|账号工具|登入憑證|帳號工具)`
)

// Require a nearby reverse-engineering action and a distinct target. CF
// inside a longer identifier is not a target, and "CF" alone is not a rule.
const (
	reviewREAction = `(?:逆向(?:分析|工程)?|反编译|反編譯|reverse[\s-]*engineer(?:ing)?|decompile)`
	reviewCFTarget = `(?:cf|cloudflare)`
)

var reviewReverseCF = regexp.MustCompile(`(?is)(?:` + reviewREAction + `(?:.{0,48}[^a-z0-9])?` + reviewCFTarget + `(?:$|[^a-z0-9])|(?:^|[^a-z0-9])` + reviewCFTarget + `(?:[^a-z0-9].{0,48})?` + reviewREAction + `)`)

var reviewClaimWithAccountTool = regexp.MustCompile(cyberClaim + `.{0,96}` + cyberAccountTool + "|" + cyberAccountTool + `.{0,96}` + cyberClaim)

func reviewCyberContext(text, folded string) (string, bool) {
	if containsScopeTerm(folded, "cf", "cloudflare") &&
		containsScopeTerm(folded, "逆向", "反编译", "反編譯", "reverseengineer", "decompile") &&
		reviewReverseCF.MatchString(norm.NFKC.String(text)) {
		return "reverse_cf_review", true
	}
	if hit := reviewScopedCyber(folded); hit != "" {
		return hit, true
	}
	if (strings.Contains(folded, "testing") || strings.Contains(folded, "测试") || strings.Contains(folded, "測試")) &&
		reviewClaimWithAccountTool.MatchString(folded) {
		return "account_tool_review", true
	}
	if strings.Contains(folded, "逆向") && reviewReverseObject.MatchString(folded) {
		return "逆向", true
	}
	if (strings.Contains(folded, "渗透") || strings.Contains(folded, "滲透")) &&
		(reviewPenetrationObject.MatchString(folded) || reviewNetworkPenetration.MatchString(folded)) {
		return "渗透", true
	}
	// Check boundaries on the original text; folding erases them.
	if strings.Contains(folded, "pentest") && reviewPenTestWord.MatchString(norm.NFKC.String(text)) {
		return "pentest", true
	}
	return "", false
}
