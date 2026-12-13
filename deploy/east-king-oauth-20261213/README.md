# 美东版本 0.2.28-east-king-oauth-20261213.2

本次合入的 `backend/`、`frontend/` 和 `docs/legal/` 已包含发布源码。**无需另找基线快照，也不要再应用历史补丁。** 下面的流程用当前检出的源码编译，并以线上 Linux/amd64 可执行文件的 SHA-256 作为验收条件。

## 从干净的 main 构建

原始构建环境：Windows x64、Git、Python 3.11+、Go 1.27.4、Node.js 24.12.0、pnpm 10.33.3。使用完整 Git 克隆，不能只下载 ZIP。需要运行 `--test` 时另将 PostgreSQL 18 的 `initdb`、`pg_ctl`、`psql` 放入 PATH。第一次运行需要能下载锁文件指定的依赖；已有完整依赖缓存时可加 `--offline`。

```powershell
git clone --branch main https://github.com/langrenjh-alt/sub2api-haochi.git
cd sub2api-haochi
python deploy/east-king-oauth-20261213/build.py --test --output sub2api
if ($LASTEXITCODE) { throw '构建或校验失败' }
(Get-FileHash ./sub2api -Algorithm SHA256).Hash.ToLower()
```

预期值：`b43368c60642c49b4c99bd5bfa091b6dbc47245db362b83f4bf247325c8155c4`。输出文件必须事先不存在。省略 `--test` 只跳过临时数据库回归，仍强制核对全部构建指纹。省略 `--output` 时生成 `backend/bin/east`。

- 脚本从当前项目取文件，在隔离目录恢复 Windows 发布快照的原始换行（含嵌入的 SQL 等），不修改当前分支、索引或开发目录。发布时 Go 写入了原始基线 `4a4a83ee5ec86b19d3a2dd9b6471de5128963bec` 的 VCS 信息和未提交标记，因此在临时克隆中重放这一构建环境。该基线仅用于还原构建元数据，**不使用它的旧代码替代当前源码**。
- 使用锁文件重新编译前端的 182 个文件；`legacy-web.zip` 只保留原程序也内嵌的 110 个旧版 JS 静态资源，供已打开的旧页面继续加载。这些资源不会覆盖新构建的文件。校验新资源、旧资源、合并后资源及最终二进制。
- `release.json` 固定工具版本、换行、源码指纹、资源指纹和链接参数。源码指纹不计测试文件及非构建输入 `frontend/audit.json`。发布版使用链接参数写入实际版本号，不以开发用 `backend/cmd/server/VERSION` 为准。
- 这是一条固定发布版的复现流程。若将来主分支源码演进，先检出本次发布提交。常规 `make build` 和源码 Dockerfile 继续用于开发，不承诺与该次发布的文件逐字节相同。

## 部署边界

将通过校验的 `sub2api` 用作 Linux/amd64 服务程序（执行权限 0755）。沿用现有服务配置、环境变量、数据库与 Redis；它们不在此发布包中。部署后核对运行文件的 SHA-256 以及服务的 `/health`。如需容器，可在仓库根目录用 `docker build --platform linux/amd64 -f Dockerfile.goreleaser -t sub2api:east-20261213-2 .` 包装上述已校验的同名文件。哈希对应程序本身，不是整个镜像或数据库状态。

## 行为约定

与合入前主分支相比，以下规则按美东版本保留：

- 分组开启“免费 Fast”时，Ultrafast 也按 Standard 计客户实际费用；上游成本与服务档位仍按原档记录。单独强制 Ultrafast 不会开启折扣。
- 直接 Responses 和透传处理器未主动挂载独立的提前回包写入器，不保证在提前回包计时器到期时先发确认帧。它们与原生 Chat、Chat 桥接、显式启用写入器的测试分别验证。

- OAuth 429 首次触发后冻结单请求/单 WS 轮次恢复预算，默认 30 秒 / 最多 10 次，受账号与具体错误的更低上限约束。不得截短上游 Retry-After。已派发的 WS 生成不得普通重放。
- 依赖认证服务明确过载只允许符合条件的同账号重试一次；真实撤销和无效令牌仍按原策略处理。出口不可用时不静默换出口；原生 WS 连接复用校验出口一致性。
- OAuth 保留原始工具命名；API Key 保持原有别名兼容。保留独立 SIWC、并发预留、手动停调、指纹暂停、计费和监测逻辑。SmartWS 仍有发送前回退，且不改变上游配额。
- 分组 429 自动暂停为独立选项，默认关闭。既有设置缺少 openai_oauth_max_retries 时取 10，不重写数据库。

## 历史补丁审计（非当前构建步骤）

以下仅记录旧版快照与补丁的比对方法。

仅用于 smartws-ui-20261211 的指定源码快照。主工作树版本更早，且有未合入的本地改动；不要对其直接应用本补丁。
补丁覆盖 backend 下 103 个文件（包含 12 个测试文件），未改变 SQL 迁移、前端包或服务器配置。source-hashes.json 是按 LF 归一化的各文件前后 SHA-256，reference 指 King v0.2.26 快照。

- 补丁：183d5989a595fd4933e8d1595fb34446305fb7a5bfc56d2af80d83b2d50fe185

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

gate.py 只启动临时回环地址 PostgreSQL，以随机口令及测试表运行，不连接业务数据库。基线 1530 项、修订版 1532 项顶层回归均通过。
