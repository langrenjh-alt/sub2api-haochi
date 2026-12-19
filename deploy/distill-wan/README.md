# 可选：外网流量采集器

管理端的外网流量页读取本机的 `/var/lib/distill-wan/public/YYYY-MM-DD.json`。
未安装采集器时页面显示缺失数据，不补零，也不影响转发和计费。

此示例适用于使用 systemd、Python 3（含 sqlite3）及 nftables 的 Linux 主机。
计数器统计指定接口收发的公网 IP 字节，排除回环和规则中列出的非公网网段。
若主机位于 NAT 后，接口地址为私网地址，示例规则可能不会计入外网流量。
数据为整机接口统计，不代表单个用户或应用的账单用量。

## 部署前配置

1. 把 `wan.py` 和 `wan.nft.example` 安装到 `/opt/distill-wan/`，规则文件改名为 `wan.nft`。
   文件及目录由 root 持有、仅 root 可写。将规则中的所有 `eth0` 换成实际外网接口。
   用 `nft -c -f /opt/distill-wan/wan.nft` 校验规则，确认表名 `inet distill_wan` 未被占用。
   采集器在计数器不存在时加载此表，不清空现有规则。
2. 以 `distill-wan.service.example` 为模板创建 systemd 服务 `distill-wan.service`。
   将 `Group=sub2api` 调整为管理后端所在的只读组。
   创建 `/var/lib/distill-wan` 和其子目录 `public`（root:只读组，0750），
   以及子目录 `private`（root:root，0700）；SQLite 账本只保存在 private 下。
   管理后端只需对 public 目录有读取权限，容器部署时将其只读挂载到相同路径。
3. 安装服务文件后运行 `systemctl daemon-reload`、`systemctl enable --now distill-wan.service`。
   首次采样建立基线，之后每 10 秒采样，按 UTC 每 5 分钟聚合并原子发布。
   核对服务状态、当天的 JSON 文件和页面覆盖率。采集间隔超过 300 秒或计数器重置时不估算流量。

## 本地测试

在本目录运行 `python3 -B test_wan.py` 和 `python3 -B test_wan_long.py`。
两者只使用合成数据和临时 SQLite，不操作系统计数器。
