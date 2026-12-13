# OpenAI OAuth 发布补丁 0.2.28-east-king-oauth-20261213.2

仅用于 smartws-ui-20261211 的指定源码快照。主工作树版本更早，且有未合入的本地改动；不要对其直接应用本补丁。
补丁覆盖 backend 下 103 个文件（包含 12 个测试文件），未改变 SQL 迁移、前端包或服务器配置。source-hashes.json 是按 LF 归一化的各文件前后 SHA-256，reference 指 King v0.2.26 快照。

- 补丁：183d5989a595fd4933e8d1595fb34446305fb7a5bfc56d2af80d83b2d50fe185

## 行为约定

- OAuth 429 首次触发后冻结单请求/单 WS 轮次恢复预算，默认 30 秒 / 最多 10 次，受账号与具体错误的更低上限约束。不得截短上游 Retry-After。已派发的 WS 生成不得普通重放。
- 依赖认证服务明确过载只允许符合条件的同账号重试一次；真实撤销和无效令牌仍按原策略处理。出口不可用时不静默换出口；原生 WS 连接复用校验出口一致性。
- OAuth 保留原始工具命名；API Key 保持原有别名兼容。保留独立 SIWC、并发预留、手动停调、指纹暂停、计费和监测逻辑。SmartWS 仍有发送前回退，且不改变上游配额。
- 分组 429 自动暂停为独立选项，默认关闭。既有设置缺少 openai_oauth_max_retries 时取 10，不重写数据库。

## 复现

在项目目录使用 PowerShell，安装 Go 1.27.4、Python 3、PostgreSQL 18 命令行工具，依赖使用本机缓存。将基线快照放在 .task-artifacts/smartws-ui-20261211。以下命令创建新目录，遇同名目录停止。使用 git apply 前先校验基线；在无外层 Git 的临时目录亦可应用补丁。

    $kit=(Resolve-Path deploy/east-king-oauth-20261213).Path
    $out=Join-Path (Resolve-Path .task-artifacts).Path 'king-oauth-recheck'
    if (Test-Path $out) { throw '目标已存在' }
    python "$kit/rebuild.py" $out
    if ($LASTEXITCODE) { throw '基线或补丁校验失败' }
    cd $out
    $env:GOPROXY='off'; $env:GOWORK='off'
    python gate.py BASELINE
    python gate.py MODIFIED

gate.py 只启动临时回环地址 PostgreSQL，以随机口令及测试表运行，不连接业务数据库。基线 1530 项、修订版 1532 项顶层回归均通过。以后发布应使用修订版源树或将等价改动合入新基线，勿以未合并工作树覆盖线上程序。
