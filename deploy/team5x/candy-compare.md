# Team5x 糖果题对照已停用

9L9 的 Team5x（分组 2）只运行原指纹检测。保留指纹开关、检测频率、重试、隔离及恢复规则。新版已移除糖果题任务、对照查询和账号页的对照记录。

发布时移除旧的 `EAST_TEAM5X_CANDY_COMPARE` 服务配置。完成平滑切换并等旧实例退出后，核对 `fingerprint_jobs` 仍有新记录，`team5x_candy_observations` 不再产生新任务。

原观察表和历史记录保留，`candy-compare.sql` 仅用于说明旧表结构，新部署无需执行。恢复旧程序时可继续保持对照开关关闭。
