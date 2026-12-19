# 号池 v0.2.29 发布

主程序基于 `071e473c` 的在用二开版合并官方 `v0.2.29`，保留 SmartWS、SIWC、分组计费、指纹检测、出口轮换和限流恢复。独立的 4948 转发脚本与回归测试在 [siwc-model-shim](../siwc-model-shim/README.md)。本目录不保存线上配置或凭据。

## 编译

在干净的 Git 检出中使用 Go 1.27.5、Node 24、pnpm 10.33.3、Python 3.11 及以上。先安装锁定的前端依赖，再从仓库根目录执行以下命令。

```sh
pnpm --dir frontend install --frozen-lockfile --ignore-scripts
pnpm --dir frontend run build
python3 deploy/east-0.2.29/build.py --output backend/bin/east
```

输出为内嵌前端的 Linux amd64 程序和同名 JSON 清单。编译器只在临时目录中恢复 266（混合行尾）和 268（CRLF）迁移的历史行尾，逐项比较全部迁移校验值。旧页面使用的内容寻址静态文件来自前一版发布包和已核验的增量资源包。历史页面入口、凭据和用户数据不在增量包内。

## 平滑更新

如需临时过渡程序，可在同一源码和前端构建上执行以下命令。

```sh
python3 deploy/east-0.2.29/build.py --bridge --output backend/bin/east-bridge
```

过渡程序使用仅在该次编译生效的 Go overlay，保留请求处理、用量记录和计费，暂停后台单例任务。启动仍会检查并执行数据库迁移，必须先核对生产迁移记录。相对于早期版本，除 `243_ollama_cloud_channel_monitor_provider.sql` 扩展两张监控表的可选提供商外，另有 `268_local_ipv6_readiness.sql` 为新建或换址的本机 IPv6 代理增加就绪状态和绑定校验，保留旧绑定。管理端外网流量页的可选采集器见 [distill-wan](../distill-wan/README.md)。两个实例共用数据库和 Redis 时启动进程需设置 `SUB2API_ROLLING_OVERLAP=1`，防止清理另一个进程的活跃槽位。

仅把新连接切到已验证的临时实例。等待原端口正在处理的流结束，再替换正式程序，核对版本、健康检查、静态资源和真实流量。恢复正式端口接流后，等过渡服务排空再停止。保留原程序和对应清单用于回退，不要将临时程序作为常驻服务。
