# 本机固定 IPv6 代理管理

## 使用

IP管理 → 添加代理 → **本机IPv6**。可指定完整 IPv6 创建一条，也可留空随机创建
1–10,000 条。批量操作按 200 条提交，显示进度；停止后保留已经完成的批次。
每条代理拥有独立认证、固定 IPv6 出口，可在账号编辑中按普通代理绑定。
列表中的 `127.0.0.1:33128` 是本机代理入口，标注的 IPv6 才是实际出口。

编辑支持名称、IPv6 地址及启停；换址保持入口和认证不变。正在使用的连接须排空后
换址或删除；绑定账号的条目须先解绑。删除会同步删除该功能拥有的本机 `/128`。
连接测试通过真实 HTTPS 请求核对实际出口是否等于指定地址。

## 自动就绪检查

新增或换址后，启用的本机 IPv6 代理先进入「待就绪」。后台依次通过 Cloudflare
和 api6.ipify.org 做 HTTPS 检查，两个站点返回的出口地址都与分配地址一致后才允许新绑定。
手动「测试连接」不改变就绪状态，也不受后台缩短的超时限制影响。

- 同一数据库最多同时检查 32 条；有积压时每 250 毫秒按空位补充，不等待上一批全部结束。
  暂无到期任务或领取失败时等待 2 秒。按到期时间领取，页面的下次检查时间表示最早可重试时间。
- 后台单次 HTTP 请求最多 6 秒，两站合计最多 10 秒。失败后依次等待
  5、15、30、60、120、300 秒，之后每次等待 300 秒。
- 停用会暂停检查。换址、停用或删除后，旧检查结果不会覆盖新状态。已有的历史绑定不受影响。

## 实现

- 数据库增量迁移 `251_local_ipv6_proxies.sql`：`kind`、`local_ipv6_address`、
  `local_ipv6_id`。现有记录保持 `external`，现有账号绑定不变。
- 主程序以原 `sub2api` 用户运行，通过权限受控 Unix socket 操作独立 helper。
- Helper 仅监听回环，HTTP 代理认证后固定源 IPv6，支持 CONNECT/普通 HTTP。
  目标为公网 IPv6 的 80/443；IPv4-only 目标不经过此出口，亦不自动直连回退。
- 地址在分配前验证归属、保留网段和冲突。密码 SHA256 保存在 helper 状态文件，
  原认证明文仅保存在原代理管理数据库中；日志和验收报告不输出密码。
- `/var/lib/sub2api-ipv6/state.json` 以 0600 原子写入，包含所有权日志与分配游标。
  每 30 秒恢复受管地址；主程序以数据库为准修复跨服务事务中断产生的不一致。
- 新地址以 `preferred_lft 0 valid_lft forever` 配置：显式绑定仍可出网，但不抢占
  原有服务的默认 IPv6 源地址选择。不修改默认路由、Netplan 或全局 sysctl。
- 开机自动恢复地址；没有刷新出口的定时轮换。

## 生产部署参数

- 从网络提供商分配的 IPv6 地址段中选取前缀，指定实际的网卡名，并排除所有现有服务使用的子网。
- 服务：`sub2api-ipv6.service`，可执行文件：`/opt/sub2api-ipv6/ipv6-agent`。
- 控制：`/run/sub2api-ipv6/control.sock`，权限为 0660，所有者及属组为 root:sub2api。
- 环境：`/etc/sub2api/local-ipv6.env`；主服务新增 `95-local-ipv6.conf`。

## 构建与回归

```sh
cd frontend && pnpm build && cd ../backend
go test -tags=unit ./internal/service ./internal/repository ./internal/handler/admin \
  ./internal/handler/dto ./internal/pkg/localipv6 ./migrations \
  -run 'Test.*(Proxy|LocalIPv6|Refund|GroupRefund)' -count=1
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -tags embed \
  -ldflags '-s -w ' -o sub2api ./cmd/server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags '-s -w' \
  -o ipv6-agent ./cmd/ipv6-agent
```

先部署 helper 单元与环境，待状态接口就绪，再启用主程序 drop-in。
保留原二进制、数据库完整备份和配置摘要；先在独立数据库/网络中执行增删改与回退。
运行中替换 helper 会断开正在经过它的连接，应先排空。

## 回退

恢复备份的主程序并移除新增的 systemd drop-in。若仍有账号绑定本机 IPv6 代理，
保留相关数据库字段与 helper，避免账号失去出口；不要用旧的完整备份覆盖新业务数据。

## 验收口径

逐条执行原生连接测试（Cloudflare HTTPS trace）及 ChatGPT HTTPS trace，要求 HTTP 200
且响应源 IP 等于分配 IPv6。报告记录时间、逐次结果与重试，不将抽样当作全量。
这验证网络连接与固定出口；上游账号授权、模型权限、额度和未来风控由对应业务另行验证。
