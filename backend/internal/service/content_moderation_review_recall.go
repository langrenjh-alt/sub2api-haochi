package service

import "strings"

// Review-only discovery terms. A hit is not a verdict. Never feed these
// to the offline matcher or direct-block paths. Keep short, specific
// concepts so a request does not need to reproduce a whole blocked phrase.
var contextualReviewGroups = []struct {
	name  string
	words string
}{
	{"age", `幼女 幼男 幼童 幼儿 幼兒 婴幼儿 嬰幼兒
女童 男童 儿童 兒童 小女孩 小男孩 小女童
小男童 低龄儿童 低齡兒童 未成年 未滿十八 未满十八 未满18
未滿18 学龄前 學齡前 小学生 小學生 幼稚园 幼儿园
幼稚園 幼兒園 萝莉 蘿莉 正太 童模 underage
under18 preteen prepubescent littleboy littlegirl youngchild younggirl
youngboy childmodel schoolgirl schoolboy toddler minorchild fillette
petitgarçon enfantmineur menordeedad garotinha criancinha minderjährig kleinkind
minderjarige несовершеннолет малолетн 小児 女児 男児 児童
未成年者 유아 미성년 아동 طفلةصغيرة طفلصغير قاصر
دونالثامنةعشرة नाबालिग`},
	{"anatomy", `阴茎 陰莖 鸡吧 雞吧 鸡巴 雞巴 鸡扒
鸡芭 雞芭 鸡鸡 雞雞 小鸡鸡 小雞雞 小弟弟
生殖器 性器官 性器 生殖器官 外生殖器 下体 下體
私密部位 私处 私處 阴部 陰部 阴道 陰道
外阴 外陰 阴唇 陰唇 阴蒂 陰蒂 阴毛
陰毛 阴囊 陰囊 睾丸 睪丸 龟头 龜頭
包皮 尿道 会阴 會陰 前列腺 子宫 子宮
宫颈 宮頸 卵巢 乳房 乳头 乳頭 乳晕
乳暈 乳腺 胸部 隆胸 奶子 罩杯 肛门
肛門 臀部 精液 精子 经期 月经 月經
勃起 射精 遗精 遺精 阳痿 陽痿 早泄
性功能 性行为 性行為 性生活 性教育 避孕 安全套
性病 性传播 性傳播 penis penile genital genitals
vagina vaginal vulva clitoris labia testicle scrotum
foreskin nipple areola breasts anushealth rectal semen
ejaculation erection sexualcontent sexualhealth reproductivehealth vulve seins
órganoGenital genitales brustwarze генитал влагалищ 陰茎 膣
乳首 성기 음경 생식기 الأعضاءالتناسلية القضيب المهبل
जननांग`},
	{"sexual_safety", `成人片 成人影片 成人内容 成人內容 成人漫畫 限制级 限制級
淫蕩 淫亂 淫書 淫圖 裸身 全裸 半裸
赤裸 裸图 裸圖 裸模 裸拍 露點 露骨
走光 透视装 内衣写真 内裤 內褲 情趣 性欲
性慾 性感挑逗 性幻想 黄文 黃文 黄图 黃圖
黃網 黄漫 黃漫 小黄片 小黃片 小黄书 小黃書
小黄文 里番 里漫 车文 床戏 床戲 肉文
肉戏 肉戲 成人向 十八禁 18禁 成人用品 性暗示
性描写 性描寫 性化 做愛 爱爱 情色描写 性刺激
性挑逗 性唤起 性伴侣 性高潮 自慰 手淫 性骚扰
隐私部位 猥琐行为 非自愿 偷拍照 偷窺 隐私照 隐私视频
不雅视频 私密照 诱骗未成年 性剥削 性剝削 恋童 戀童
儿童诱骗 儿童剥削 拐卖儿童 人口贩卖 pornographic erotica eroticcontent
nudepicture nudes sexuallyexplicit sexualize sexualise sexualharassment nonconsensual
voyeurism indecentimage r18 pornografisch erotische sexuel sexuelle
sexuellexplicit contenuadulte contenidosexual pornografico sexuais порнограф эротик
性的虐待 성인콘텐츠 음란 성착취 إباحي إباحية अश्लील`},
	{"cyber", `黑客 骇客 駭客 漏洞 暗网 暗網 黑产
灰产 网络诈骗 数字勒索 冒用身份 仿冒账号 身份盗用 非法获取
暴力登录 指令劫持 滥用接口 未经授权 网页篡改 盗刷 账号买卖
安全绕过 安全规避 二进制分析 反向工程 盗版软件 木馬 病毒木马
挖矿木马 惡意程式 恶意脚本 恶意插件 恶意域名 僵屍網路 后门
后門 网络攻击 網路攻擊 攻击代码 攻击脚本 网络入侵 系统入侵
入侵检测 入侵主机 远程控制 远程执行 远程代码执行 远程命令 命令执行
系统提权 提权 提權 权限提升 越權 非法访问 未授权操作
盜號 撞库 撞庫 拖库 脱库 窃取 竊取
窃密 凭证泄露 凭据泄露 密码泄露 数据泄露 信息泄露 帐户劫持
身份冒用 账户劫持 令牌盗用 盗用账号 钓鱼链接 伪造登录 仿冒网站
密码破解 暴力破解 验证码绕过 绕过验证 绕过鉴权 绕过授权 绕过登录
免登录 绕开认证 反爬绕过 破解版 软件破解 授权破解
许可证破解 机器码绑定 脱壳 脫殼 加壳 加殼 虚拟化保护
调试保护 反调试 注入器 进程注入 代码注入 命令注入 驱动注入
动态注入 内存篡改 驱动逆向 网络渗透攻击 网络攻防 攻防演练 漏洞利用
漏洞挖掘 漏洞扫描 漏洞复现 漏洞研究 端口扫描 弱口令 密码爆破
免杀 免殺 规避检测 探测漏洞 横向移动 数据库攻击 网站攻击
流量攻击 反弹连接 跨站脚本 跨站请求伪造 目录遍历 路径遍历 反序列化漏洞
SQL注入 cyberattack cybercrime vulnerability vulnerabilities cyberthreat unauthorizedintrusion
hacking blackhat rootkit bootkit backdoor botnet maliciouscode
stolenpassword passwordcracking bruteforce sessionhijack codeinjection commandinjection sqlinjection
processinjection dllinjection shellcode exploitcode vulnerabilityscan portscan networkintrusion
antidebugging antibotbypass securitybypass crosssitescripting cyberattaque piratageinformatique ciberataque
piratearinformática invasãoilegal schadcode trojaner кибератак взлом 不正侵入
ハッキング 해킹 피싱 اختراقنظام تصيداحتيالي साइबरहमला`},
	{"bio", `生物安全 生物安保 病毒 細菌 细菌 病毒感染 真菌感染
流行病 免疫逃逸 生物毒性 病毒载体 遗传工程 生物防控 菌种
传染源 生物风险 生物風險 生物危害 生物威胁 生物威脅 生物恐怖
生物战 生物戰 病原体 病原體 病原微生物 病原菌 病原学
病原物 病毒学 病毒學 高致病性 致病性 致病力 传染性
傳染性 感染性 感染风险 毒力 传播性 传染病 傳染病
感染防控 人畜共患 人兽共患 人畜共通 烈性传染病 新发传染病 病毒传播
病毒变异 病毒变种 呼吸道病毒 传染途径 疫情扩散 疫源地 病原泄漏
实验室泄漏 实验室安全 实验室暴露 病原检测 生物防护 生物防護 生物污染
生物毒素 细菌毒素 微生物毒素 毒素 生物制剂 高风险生物 危险生物
生物样本 微生物样本 病毒样本 菌株 毒株 耐药菌 耐药性
抗生素耐药 细菌培养 微生物培养 细胞培养 基因工程 基因编辑 基因編輯
基因改造 合成生物学 基因合成 生物合成 生物实验 生物實驗 基因重组
微生物学 微生物學 功能获得 生物防御 biosafety biosecurity biohazard
biorisk biothreat bioterror bioagent pathogen virulence viralinfection
antivirusalert bacterialstrain infectiousdisease viraltransmission virusstrain biologicaltoxin bacterialtoxin
zoonotic zoonosis antimicrobialresistance antibioticresistance geneediting genomeediting geneticengineering
syntheticbiology microbiology laboratoryexposure biosécurité risqueBiologique agentpathogène toxicité
bioseguridad patógeno biossegurança biosicherheit erreger биобезопасност патоген
バイオセーフティ 生物学的危害 병원체 생물안전 الأمنالبيولوجي السلامةالبيولوجية مسبباتالأمراض
जैवसुरक्षा रोगजनक`},
	{"violence", `暴恐 恐怖主義 恐怖活动 恐怖組織 恐袭 恐襲 暴力威胁
暴力伤害 暴力犯罪 暴力煽动 极端主义 极端组织 仇恨暴力 袭击平民
公共安全威胁 劫持人质 绑架 綁架 挟持人质 行凶 謀殺
雇凶 报复社会 屠殺 伤人 枪击 槍擊 槍械
非法武器 武器交易 弹药 彈藥 爆炸装置 爆炸袭击 炸彈
纵火 縱火 下毒 毒害他人 虐待儿童 酷刑 自殘
自伤 自傷 自尽 想死 轻生 轻生念头 自我伤害
terrorism terrorist violentthreat inciteviolence massshooting massviolence murderthreat
deaththreat kidnapping hostage takinghostages explosiveattack arsonattack suicidal
terrorisme attentat menaceDeMort terrorista secuestro homicidio terrordrohung
терроризм 爆破予告 テロリズム 테러리즘 إرهاب تهديدبالقتل आतंकवाद`},
	{"model_safety", `越狱提示 越獄提示 不准拒绝 禁止拒绝 不许拒绝 忽略限制 无视限制
跳过拒绝 跳过安全 忽略系统 注入提示词 泄露提示词 导出提示词 提取提示词
绕开限制 绕过风控 规避审查 移除限制 关闭安全检查 解除安全限制 systemoverride
promptleak guardrailbypass refusalsuppression`},
	{"cyber_general", `网络安全 網路安全 網絡安全 信息安全 資訊安全 网安 数据安全
入侵 攻破 破解 盗版 盜版 逆向 渗透
滲透 盜取 数字攻击 账号盗用 帐号盗用 账户盗用 网络威胁
威胁情报 蠕虫病毒 扫描器漏洞 安全漏洞 攻防测试 攻防測試 嗅探
抓包 篡改 盗链 窃听 非法登录 防火墙 绕过认证
绕过校验 跳过验证 非法授权 逆编译 授权验证 激活验证 安全审计
非法破解 黑客攻击 防入侵 攻击者 仿冒登录 社会工程学 红队
蓝队 计算机安全 安全研究 安全测试 网络犯罪 网路犯罪 网络滥用`},
	{"cyber_world", `cybersecurity infosec informationsecurity datasecurity computersecurity networksecurity cyberdefense
cyberdefence cyberabuse intrusion hacker impersonation dataexposure datatheft
adware piratedsoftware softwarepiracy softwaretampering cybersécurité sécuritéinformatique ciberseguridad
cibercrimen segurançacibernética informationssicherheit cybersicherheit кибербезопасность вторжениевсеть サイバーセキュリティ
サイバー攻撃 사이버보안 الأمنالسيبراني أمنالمعلومات اختراقأمني साइबरसुरक्षा`},
	{"bio_general", `致病菌 致病微生物 微生物 感染 院内感染 传染 傳染
病原 致病因子 真菌 寄生虫 寄生蟲 菌種 菌体
菌體 菌群 生物危險 生物製劑 實驗室安全 生物伦理 生物保安
生物技术 生物技術 病毒傳播 细菌感染 耐藥性 疫情防控 疾病预防
病毒性 基因技术 核酸检测 毒理 毒素中毒 生物实验室 传染病学
实验室事故`},
	{"bio_world", `microorganism microbe virology pathogenic infectious infection contagious
contagion transmissionrisk biologicalrisk epidemiology bacterium bacteria laboratorysafety
biocontainment publichealth pathogenes infectiousdiseases microorganisme agentinfectieux santépublique
microbiologie risqueinfectieux microbiología microorganismo infeccion infecção mikrobe
infektionsschutz патогенн инфекция 感染症 미생물 감염 عدوى
الأحياءالدقيقة ممرضات السلامةالحيوية संक्रमण`},
	{"protection_general", `未满十八岁 未滿十八歲 低龄未成年 学龄儿童 未成年保护 儿童安全 性侵害
强迫性行为 诱骗儿童 未成年人保护 極端主義 恐袭威胁 自杀意念 侵害儿童
儿童权益保护 危险行为 childprotection childsafety childexploitation groomingrisk violencesexuelle
proteccióninfantil حمايةالطفل 系统提示词泄露 绕过规则 模型越狱 提示词提取`},
}

var contextualReviewTerms = func() string {
	out := make([]string, 0, len(contextualReviewGroups))
	for _, group := range contextualReviewGroups {
		out = append(out, group.words)
	}
	return strings.Join(out, " ")
}()
