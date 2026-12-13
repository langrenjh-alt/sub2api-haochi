"""Rebuild the review-only community index from an offline pinned checkout.

Source: https://github.com/konsheng/Sensitive-lexicon/tree/68a595fb24d31bd9f882c081b4252443a69ac57b/Vocabulary
MIT, see LICENSE.konsheng. Run: python sync_community.py <checkout-root>
The service never downloads lists at runtime. Use Python 3.11 (Unicode 14).
"""
import hashlib
import json
from pathlib import Path
import sys
import unicodedata

out = Path(__file__).resolve().parent
manifest = json.loads((out / "community_sources.json").read_text(encoding="utf-8"))
rows = []
for name, expected in manifest["blobs"].items():
    data = (Path(sys.argv[1]) / name).read_bytes()
    header = f"blob {len(data)}\0".encode()
    if hashlib.sha1(header + data).hexdigest() != expected:
        raise ValueError(f"unexpected git blob: {name}")
    rows.extend(r.strip() for r in data.decode("utf-8-sig").splitlines() if r.strip())

terms = {unicodedata.normalize("NFKC", r).strip().lower() for r in rows}
# Precision-first. Use a positive risk vocabulary, not file names: generic
# lists also contain names, politics, URLs and everyday product descriptions.
groups = {
    "sexual": "强奸 强姦 强暴 性侵 性虐 性骚扰 性騷擾 迷奸 迷姦 乱伦 亂倫 色情 色情片 淫秽 淫穢 猥亵 猥褻 被迫性交 性交易 性服务 成人影片 成人电影 成人视频 成人网站 成人小說 成人小说 成人图片 成人論壇 成人论坛 成人漫画 成人動漫 成人动漫 成人直播 卖淫 嫖娼 招嫖 援交 裸照 裸聊 裸体 裸露 裸图 裸拍 裸贷 脱衣舞 偷拍 偷窥 黄色网站 黄色小说 黄色电影 黄色图片 黄网 黄片 黄图 黄书 黄站 三级片 艳照 艳片 艳情 情色 淫荡 淫乱 淫辱 淫书 淫片 淫图 淫妇 淫水 淫靡 淫欲 淫娃 淫女 淫兽 淫魔 淫贱 淫穴 淫交 强迫卖淫 幼交 恋童 性奴 童妓 雏妓 诱奸 轮奸 奸杀 人兽交 兽交 性交 性爱 做爱 口交 肛交 情趣用品 春药 催情药 迷魂药 催淫 露乳 露点 露阴 黄碟 无码视频 性视频 porn hentai xxxmovie pedophil childporn rape incest bestiality blowjob gangbang sexvideo",
    "violence": "杀人 杀手 行凶 谋杀 暗杀 刺杀 仇杀 残杀 屠杀 虐杀 枪杀 毒杀 绞杀 砍杀 碎尸 分尸 斩首 砍头 割喉 血腥 血洗 酷刑 凌迟 炸死 杀死 弄死 暴恐 恐怖袭击 恐怖主义 恐怖组织 恐怖分子 恐怖活动 暴力袭击 大屠杀 种族灭绝 种族清洗 煽动仇恨 种族歧视 纳粹主义 白人至上 仇恨言论 暴力恐怖 持刀伤人 杀害 杀戮 杀人犯 故意伤害 凶杀 虐待儿童 虐待动物 绑架 劫持 暴力袭警 滥杀 肢解 残害 毁尸 谋害 刺死 恐袭 袭击 爆炸袭击 人体炸弹 炸弹 枪支 枪械 枪击 爆炸物 持枪伤人 炸药 恐怖行动 恐怖团伙 斩杀 战争罪 活埋 血案 集体自杀 虐童 血腥暴力 genocide murder torture beheading terrorist terrorism massacre",
    "biosafety": "生物恐怖 生物战 生化袭击 生化恐怖 生物武器 生化武器 生物危害 生物威胁 病原体泄漏 生物泄漏 病原传播 生物毒素 病毒武器 细菌战 投毒 散播病毒 恶意传播病毒 bioterror biohazard bioweapon",
    "cybersecurity": "网络钓鱼 钓鱼网站 钓鱼邮件 套取密码 盗号 盗取密码 窃取密码 窃取账号 黑客攻击 网络攻击 攻击网站 非法入侵 入侵系统 入侵网站 僵尸网络 木马 恶意软件 恶意程序 勒索软件 勒索病毒 恶意代码 电脑病毒 计算机病毒 黑客工具 撞库 脱库 后门程序 数据窃取 密码窃取 信息窃取 盗取账号 密码破解 破解密码 盗取账户 黑客入侵 木馬 網路釣魚 電腦病毒 黑客软件 蠕虫病毒 phishing malware ransomware keylogger trojan spyware ddos botnet rootkit credentialtheft"
}
# Some upstream terms contain only a broad marker surrounded by a URL,
# promotion, a purely numeric variant or address. Do not turn those into hits.
needles = {k:tuple(sorted(set(v.split()),key=lambda x:(-len(x),x))) for k,v in groups.items()}
def classify(word):
    if word == "新型毒品":  # keep the one pre-existing term outside the four new categories
        return "legacy"
    if not 2 <= len(word) <= 18 or not word.isalnum() or any(c.isdigit() for c in word):
        return None
    if word.startswith(("www","http")) or word.endswith(("com","cn","net")):
        return None
    if word.isascii() and (len(word) < 5 or word not in {"terrorism", "terrorist", "genocide", "malware", "phishing", "ransomware", "spyware", "keylogger", "botnet", "rootkit", "hentai", "incest"}):
        return None
    if word in {"暴力", "袭击", "暴力游戏", "色情防治", "色情片段", "杀人游戏", "特洛伊木马"}:
        return None
    for key, markers in needles.items():
        if any(m in word for m in markers):
            return key
    return None

buckets = {k: set() for k in [*groups, "legacy"]}
for term in sorted(terms):
    kind = classify(term)
    if kind:
        buckets[kind].add(term)
active = sorted(set().union(*buckets.values()))
print({k:len(v) for k,v in buckets.items()})
payload = ("\n".join(active) + "\n").encode()
(out / "community.txt").write_bytes(payload)
print(f"files={len(manifest['blobs'])} rows={len(rows)} unique={len(set(rows))} "
      f"normalized={len(terms)} active={len(active)} sha256={hashlib.sha256(payload).hexdigest()}")
