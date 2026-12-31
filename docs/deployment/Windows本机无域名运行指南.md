# Windows 10/11 本机无域名运行指南

适用环境：Windows 10/11 开发测试机；生产环境仍为 Ubuntu 22.04.5 LTS（见[生产部署指南](生产部署指南.md)）。
本指南的全部命令已于 **2026-12-23 在本机实测通过**（详见 §12 实测记录），状态：**已验证**。

> **只想把系统跑起来**：直接看 **§7 启动全流程**（照抄命令）或 **§8 日常启动速查**。第一次运行、换机器或数据库被清空时，再回头按 §3～§6 补做一次性准备。
>
> **口令占位符说明**：本指南为公开仓库文档，不含任何真实口令。下文 `<LOCAL_DB_PASSWORD>`、`<LOCAL_ADMIN_PASSWORD>`、`<LOCAL_JWT_SECRET_32B_PLUS>` 均为占位符，请替换为你本机自设的实际值（JWT 密钥至少 32 字节）；本机配置与历史口令只留在本地环境变量，不入库。

---

## 0. 这份指南解决什么

本机**没有域名**，也不需要域名。整套系统用 `localhost` / `127.0.0.1` 回环地址跑通，不装 Nginx、不装 PgBouncer、不配 TLS 证书、不改 hosts、不依赖任何外部服务。

| 项目     | Ubuntu 22.04.5 生产                  | Windows 10/11 本机（本文）                |
| ------ | ---------------------------------- | ----------------------------------- |
| 访问入口   | 正式域名 + Nginx TLS                   | `http://localhost:5173`（Vite 开发服务器） |
| API 监听 | `127.0.0.1:8080`，由 Nginx 反代        | `127.0.0.1:8080`，由 Vite 直接代理        |
| 数据库    | PostgreSQL 18.7，经 PgBouncer `6432` | PostgreSQL 18.7 直连 `5433`           |
| Redis  | 必需（缓存 + 共享限流）                      | 不需要（`Cache=none` / `Limiter=local`） |
| 档位     | `l2`（全功能）                          | `l1`（2 核 4G 极简档）                    |
| 日志     | `/data/Aggrelay/logs/<类别>/`       | `E:\Aggrelay\logs\<类别>\`（文件日志）   |
| 时区库    | 系统 tzdata                          | Go 内嵌 `time/tzdata`（已锁进源码）          |
| 秘密     | `/etc/aggrelay/aggrelay.env`       | PowerShell 会话环境变量                   |

核心是三个约束：**回环监听、无域名代理、极简档位**。对应的配置已经准备好：`configs/aggrelay-api.local.yaml`（由 `.gitignore` 排除，不入库，不含任何口令）。

> **两边必须严格隔离（XP-11 门禁锁定）**：Windows 10/11 只承担本机测试，Ubuntu 22.04.5 是正式生产，任何一侧的临时调整都不得写进另一侧会读到的文件。
>
> | 归属 | 只属于这一侧的内容 |
> | --- | --- |
> | Windows 本机 | `configs/aggrelay-api.local.yaml`（`.gitignore` 的 `/configs/*.local.yaml` 排除，不入库）、PowerShell 会话环境变量、PG 端口 **5433**、`l1` / `Cache=none` / `Limiter=local` / `E:\Aggrelay\logs` 文件日志、`localhost:5173`、`npm.cmd` 写法 |
> | Ubuntu 生产 | `configs/profiles/l2.yaml`、PgBouncer `6432`、Redis、Nginx + 域名/TLS、`/data/Aggrelay/logs/app` 文件日志、systemd 单元、`/etc/aggrelay/aggrelay.env` |
> | 共享且必须中立 | `web/package-lock.json`（已统一官方源）、`.gitattributes`、`sql/`、`internal/`、`tests/gates/`、`Makefile`、CI workflow —— 改这些文件必须同时满足两边，禁止写入本机端口、路径或云厂商内网镜像 |
>
> 本轮所有共享文件的改动都以「两边行为一致」为目标；本机特化值只出现在本指南与被忽略的本地配置里。加速手段（镜像、代理、DNS）放在各自机器的环境层，不写进仓库。

---

## 1. 前置环境与端口

实测版本：

| 工具            | 版本                | 本机位置 / 说明                                                                       |
| ------------- | ----------------- | ------------------------------------------------------------------------------- |
| Go            | 1.27.5            | `D:\Program Files\Go\bin\go.exe`（不在 PATH 时需先加）                                  |
| Node.js / npm | v22.23.4 / 10.9.9（**本机可用，非目标版本**） | 已装；`web/node_modules` 已存在；目标为 24.14.0 / 11.x，见下方说明                          |
| Git           | PortableGit       | 全局 `core.autocrlf=true`，由仓库 `.gitattributes` 兜住换行                               |
| PostgreSQL    | 18.7（EDB 18.7-4）  | **已安装**，Windows 服务 `postgresql-x64-18`，`D:\Program Files\PostgreSQL\18`，端口 5433 |
| Redis         | 3.0.504（旧版）       | 已在本机 6379 运行，但本方案不用它                                                            |

> **Node 版本偏差（已记录，不影响本机运行）**：项目目标是 Node.js **24.14.0 / npm 11.x**（CI 与生产构建机一致）；本机 22.23.4 / 10.9.9 满足 Vite 5.4 的 engines（`^18 || >=20`），本轮 `npm ci`、`npm.cmd run dev`、`npm run build` 全部实测通过，作为本机测试环境可接受。**不要因为这个偏差把仓库的 Node 版本改成本机版本** —— 那会影响 CI 与 Ubuntu 生产构建机。两侧软件与版本的完整区分见[版本策略 §6](../architecture/版本策略.md)。

需要空闲的端口：`8080`（API）、`5173`（Vite）；PostgreSQL 已占用 `5433`（本机安装时选定，5432 未使用）。先确认：

```powershell
netstat -ano | Select-String ":5433|:8080|:5173"
```

准备 Go 工具链（每个新开的终端窗口都要执行一次，原因见 §7.0）：

```powershell
$env:PATH = "D:\Program Files\Go\bin;$env:PATH"
go version
```

> 若用 Git Bash，等价写法是 `export PATH="/d/Program Files/Go/bin:$PATH"`。

---

## 2. 无域名的请求链路（先看懂再动手）

```
浏览器 http://localhost:5173
   │  页面、静态资源由 Vite 提供
   │  /api、/healthz、/readyz、/metrics 由 Vite 代理
   ▼
http://127.0.0.1:8080   （Go API，Host: 127.0.0.1，Network.BindMode: loopback）
   ▼
127.0.0.1:5433          （PostgreSQL 18.7，直连，无 PgBouncer）
```

关键点：

- 前端 `web/src/utils/request.js` 的 `baseURL: ''`，即所有请求走**相对路径**，由 `web/vite.config.js` 的 `server.proxy` 转发到 `http://127.0.0.1:8080`。浏览器与 API 同源，不需要 CORS、不需要域名、不需要 Cookie domain。
- 需要联调别的 API 时才用 `VITE_API_TARGET` 覆盖，本机保持默认即可。
- `Network.BindMode: loopback` 下配置校验会拒绝任何非回环的 `Host` / 依赖地址，正好契合无域名本机。
- 前端「测试环境」徽标**只在 Windows 浏览器 + 无域名回环地址**（`localhost` / `127.*` / `::1`）显示，判定内核在 `web/src/utils/env-core.js`。所以本机打开 `localhost` 会看到徽标，这是预期行为，且它只影响 UI，不参与权限或数据决策。
- 不要用 `127.0.0.1:5173` 之外的地址访问，也不要写死任何域名；母版禁止固化真实部署域名（G10-11）。

---

## 3. 使用本机已安装的 PostgreSQL 18.7（无需再装）

本机已由 EDB 图形安装包装好 PG18.7 并注册为 Windows 服务，**不要再下载便携版，也不要另起实例**。先确认：

```powershell
Get-Service postgresql-x64-18 | Select-Object Name,Status
& "D:\Program Files\PostgreSQL\18\bin\psql.exe" --version      # psql (PostgreSQL) 18.7
$env:PGPASSWORD = "<安装时设定的 postgres 超级用户口令>"
$env:PGCLIENTENCODING = "UTF8"
& "D:\Program Files\PostgreSQL\18\bin\psql.exe" -h 127.0.0.1 -p 5433 -U postgres -d postgres -c "select version();"
```

| 项     | 本机实测值                                                                                                              |
| ----- | ------------------------------------------------------------------------------------------------------------------ |
| 安装根目录 | `D:\Program Files\PostgreSQL\18`（注册表 `HKLM:\SOFTWARE\PostgreSQL\Installations\postgresql-x64-18`，Version `18.7-4`） |
| 数据目录  | `D:\Program Files\PostgreSQL\18\data`                                                                              |
| 服务    | `postgresql-x64-18`，运行账户 `NT AUTHORITY\NetworkService`                                                             |
| 端口    | **5433**（安装时选定；5432 未被任何实例占用）                                                                                      |
| 超级用户  | `postgres`，口令为安装时设定，**只经 `PGPASSWORD` 传入，不写入仓库**                                                                   |
| 可用扩展  | `pgcrypto` 1.4、`citext` 1.8、`uuid-ossp` 1.1、`pg_stat_statements` 1.12                                              |

> **locale 说明**：本机集群 locale 是 `Chinese (Simplified)_China.936`，但业务库按 §4.1 的 `-v db_locale=C` 建成 `C`/`C`/UTF8、`timezone=UTC`，与 Ubuntu 的 `C.UTF-8` 差异被收敛在单个变量里。PG18 中 `SHOW lc_collate` 已不是有效 GUC（会报「无法识别的配置参数」），需要查 locale 时用 `select datcollate, datctype from pg_database where datname=current_database();`。
>
> 服务由 Windows 管理，本指南不启停它；确需重启用 `Restart-Service postgresql-x64-18`（需管理员权限），不要用 `pg_ctl` 直接操作服务的数据目录。
>
> 目标版本决策（16.16 → 18.7）与官方发布依据见[版本策略 §5](../architecture/版本策略.md)。

---

## 4. 建库：本机必须绕开的两个 Windows 坑

仓库的全量基线在 `sql/`（详见[全量数据库基线与创建方法](../../sql/README.md)）。Ubuntu 用 `install.sql` 一键安装，Windows 有两个硬差异，已在本轮修复并加门禁锁定：

1. **locale 不同** → 执行 `01_创建数据库.sql` 时必须加 `-v db_locale=C`（脚本默认值仍是 Ubuntu 的 `C.UTF-8`）。
2. **Windows 版 psql 的 `\ir` 无法解析中文文件名**（`-f` 直接给中文路径则正常）→ 不用 `install.sql`，改成按同一顺序逐个 `-f` 执行 7 个文件。

### 4.1 创建角色与数据库

在仓库根目录 `E:\Aggrelay` 执行（PowerShell）：

```powershell
$PG = "D:\Program Files\PostgreSQL\18\bin"
# 超级用户口令（安装时设定，不写进仓库）只经 PGPASSWORD 传入；应用角色口令另设且 >=16 字符
$env:PGPASSWORD = "<安装时设定的 postgres 超级用户口令>"
$env:AGGRELAY_DB_PASSWORD = "<LOCAL_DB_PASSWORD>"
$env:PGCLIENTENCODING = "UTF8"

& "$PG\psql.exe" -h 127.0.0.1 -p 5433 -U postgres -d postgres `
  -v db_user=aggrelay_api -v db_name=aggrelay `
  -v db_password=$env:AGGRELAY_DB_PASSWORD -v db_locale=C `
  -f "sql/01_创建数据库.sql"
```

期望输出 `CREATE ROLE` / `CREATE DATABASE` / `ALTER DATABASE` / `REVOKE` / `GRANT` / `COMMENT` 与完成提示。

### 4.2 按序执行基线（替代 install.sql）

顺序**不可颠倒**：表 → 约束 → 索引 → 函数与事件 → 视图 → 初始化数据 → 迁移版本台账。

```powershell
$TENANT = "00000000-0000-0000-0000-000000000001"
$files = @(
  "02_创建表结构.sql", "03_创建约束.sql", "04_创建索引.sql",
  "05_创建函数与触发器.sql", "06_创建脱敏视图.sql",
  "07_初始化数据.sql", "08_迁移版本台账.sql"
)
foreach ($f in $files) {
  Write-Host "=== $f ==="
  & "$PG\psql.exe" -h 127.0.0.1 -p 5433 -U aggrelay_api -d aggrelay `
    -v ON_ERROR_STOP=1 -v tenant_id=$TENANT -v tenant_slug=default -f "sql/$f"
  if ($LASTEXITCODE -ne 0) { throw "基线文件执行失败: $f" }
}
```

每个文件自带 `BEGIN/COMMIT`，输出以 `COMMIT` 结尾即成功。`07` 会写入首个租户与七角色、功能点、Casbin 策略；`08` 回填 35 条迁移的 SHA-256 台账，使 `aggrelay-migrate` 认定历史迁移已应用。

### 4.3 结构验收（必做）

```powershell
& "$PG\psql.exe" -h 127.0.0.1 -p 5433 -U aggrelay_api -d aggrelay `
  -v ON_ERROR_STOP=1 -f "sql/verify.sql"
```

必须看到 `=== VERIFY_OK：全部结构、数据、脱敏与约束断言通过 ===`。任一断言失败会以非零退出码结束。

> G17-02 门禁会实时比对 `deploy/migrations/*.sql` 的 SHA-256 与台账；**不要手动改写 SQL 文件的换行**（`.gitattributes` 已设 `*.sql -text`），否则 Windows 与 Ubuntu 会算出不同哈希。

---

## 5. 配置与环境变量

仓库已放好 `configs/aggrelay-api.local.yaml`（被 `.gitignore` 的 `/configs/*.local.yaml` 排除），关键项：

```yaml
Profile: l1
Network: { BindMode: loopback }
Adapters: { Storage: local, Cache: none, Limiter: local, Database: single, WorkerCoordinator: none }
Log: { Mode: file, Path: E:\Aggrelay\logs\app, KeepDays: 14, Compress: true, Rotation: daily }
Database: { Host: 127.0.0.1, Port: 5433, ... }   # l2 的 6432 是 PgBouncer，本机直连 5433
```

为什么**不要直接拿 `configs/profiles/l1.yaml` 启动**：它的 `Log.Mode: file` + `/data/Aggrelay/logs/app` 是 Ubuntu 生产绝对路径，在 Windows 上不可用；且 `l2.yaml` 要求 PgBouncer(6432) 与 Redis 密码。本地配置把日志根改为 `E:\Aggrelay\logs\app`、把数据库直连 5433，两边严格隔离（XP-15 门禁锁定）。

设置环境变量（每个新 PowerShell 窗口都要执行）：

```powershell
$env:AGGRELAY_DB_PASSWORD = "<LOCAL_DB_PASSWORD>"                    # 必填，与 §4.1 一致
$env:AGGRELAY_JWT_SECRET  = "<LOCAL_JWT_SECRET_32B_PLUS>" # 必填，>=32 字节
# $env:AGGRELAY_WEBHOOK_SECRET = "..."   # 可选；不设时回调接口返回 503，不影响其它接口
```

`config.Load` 会 fail-fast 校验：缺数据库密码或 JWT 密钥、密钥短于 32 字节、`MaxBytes` 小于 `MaxUploadBytes`、非回环 Host 等都会明确报错退出。

> 想验证 `l2` 全功能档（需要 Redis）时：把 `Adapters.Cache` 改为 `redis-single`、`Limiter` 改为 `redis`、`Database.Port` 视是否装 PgBouncer 决定（本机 PG18 为 5433），并额外设置 `AGGRELAY_REDIS_PASSWORD`。本机 Redis 是 3.0.504 旧版，建议只在需要时启用。

---

## 6. 引导首个管理员（只做一次）

仓库不内置任何账号口令。用离线命令创建，密码**只从标准输入**传入：

```powershell
$TENANT = "00000000-0000-0000-0000-000000000001"
'<LOCAL_ADMIN_PASSWORD>' | go run ./cmd/aggrelay-bootstrap `
  -config configs/aggrelay-api.local.yaml `
  -tenant $TENANT -username admin -role admin -password-stdin
```

期望：`引导完成：... username=admin role=admin 新建用户=true 授权数=70`。

注意点：

- 真实 flag 是 **`-tenant`** 与 **`-password-stdin`**；仓库早期 SQL 注释里写过的 `-tenant-id` / `-password '<口令>'` 并不存在，且会把明文口令暴露在命令行与历史里，本轮已修正并加 G17-11 门禁锁定。
- 该命令只加载数据库配置，**不需要** Redis 与 JWT 秘密。
- 引导会进程外写 `casbin_rule`。如果 API **已经在运行**，必须重启 API，否则内存策略未同步会出现 `/auth/me` 角色为空、新端点 403。正确顺序是「建库 → 引导 → 启动 API」。

---

## 7. 怎么启动：用哪个终端、在哪个目录、开几个窗口、输什么命令

本节是**可直接照抄的操作手册**。只是想把系统跑起来，从 §7.1 开始逐条做；在本机当前状态（库已建好、admin 已引导）下，全程只需 **2 个 PowerShell 窗口 + 2 条启动命令**。赶时间可以直接看 §8 速查表。

### 7.0 三个必须先明确的前提

| 问题                   | 答案                                                                                                                                                                                           |
| -------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 用 CMD 还是 PowerShell？ | **PowerShell**（Windows 10/11 自带，Windows PowerShell 5.1 即可）。本指南的环境变量写法 `$env:XXX = ...`、续行符 `` ` ``、以及 `curl.exe` 的说明都基于 PowerShell；CMD 写法见 §7.7，能用但更容易踩引号转义的坑。                               |
| 在哪个目录执行？             | 仓库根目录 **`E:\Aggrelay`**（后端启动、bootstrap、门禁都在这里）。只有前端窗口要进 `E:\Aggrelay\web`。**不要**在 `C:\Users\...` 或桌面直接敲 `go run ./cmd/aggrelay-api`，因为 `./cmd/...`、`configs/...`、`./data/files` 全是相对当前目录的路径。 |
| 要开几个窗口？              | **2 个常驻窗口**（窗口 A 后端、窗口 B 前端）+ 可选的 1 个临时验证窗口。两条启动命令都是**前台阻塞**的，窗口不能关、不能按 `Ctrl+C`，关掉就等于停服务。                                                                                                   |
| `npm` 命令怎么写？         | **写 `npm.cmd`**（`npx` 同理写 `npx.cmd`）。本机 PowerShell 执行策略禁止加载 `npm.ps1`，详见 §7.1 的说明框。                                                                                                          |

**怎么打开 PowerShell 并直接落在项目目录（推荐，最省事）**：

1. 打开资源管理器，进入 `E:\Aggrelay`；
2. 把地址栏里的路径删掉，输入 `powershell` 后回车 —— 会在**当前目录**打开一个 PowerShell 窗口，提示符形如 `PS E:\Aggrelay>`；
3. 用同样方式再开第二个窗口；或者 `Win + R` → 输入 `powershell` → 回车，再手动执行 `Set-Location -Path 'E:\Aggrelay'`。

> 不需要管理员权限，不需要 Windows Terminal，也不需要"以管理员身份运行"；只有 §3 里重启 PostgreSQL 服务才需要管理员。

**环境变量是"每个窗口独立"的**：`$env:AGGRELAY_DB_PASSWORD` 只在设置它的那个 PowerShell 进程里有效。新开窗口、关掉重开、重启电脑后都要重设；它不写进系统、不写进注册表、也不写进仓库文件 —— 这正是 §5 的设计（秘密只存在于会话内存）。


### 7.1 启动前检查（每次开机做一次，约 10 秒）

在任意一个 PowerShell 窗口执行：

```powershell
Set-Location -Path 'E:\Aggrelay'
$env:PATH = "D:\Program Files\Go\bin;$env:PATH"     # Go 不在系统 PATH，每个新窗口都要执行一次
go version            # go version go1.27.5 windows/amd64
node --version        # v22.23.4
npm.cmd --version     # 10.9.9
Get-Service postgresql-x64-18 | Select-Object Name,Status    # Status 必须是 Running
netstat -ano | Select-String ":5433|:8080|:5173"
```

按结果判断：

- `5433` 有 `LISTENING` → PG18.7 服务正常（由 Windows 服务托管，**不用手动启动**）。
- `8080` / `5173` **没有** `LISTENING` → 可以往下走。
  |  |  |
  | --- | --- |
- `8080` 或 `5173` 已被占用 → 说明上一轮启动的窗口还在跑，**不要重复启动**，直接开浏览器访问 `http://localhost:5173`；若要重启，先到对应窗口按 `Ctrl+C`，或用 `netstat -ano | Select-String ":8080"` 找到 PID 后 `Stop-Process -Id <PID>`。

> **本机的 npm/npx 执行策略坑（必读）**：本机 `Get-ExecutionPolicy -List` 各 Scope 均为 `Undefined`，默认禁止运行 PowerShell 脚本。因此在 PowerShell 里写 `npm --version` 会解析到 `npm.ps1` 并报「无法加载文件 ...\npm.ps1，因为在此系统上禁止运行脚本」，写 `npx` 同理。**一律写 `npm.cmd` / `npx.cmd`**（批处理不受该策略限制，实测均可用）。想一劳永逸可执行 `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`（仅当前用户、无需管理员），之后 `npm` / `npx` 也能直接用；CMD 下没有这个坑（`npm` 直接走 `npm.cmd`）。本指南后续所有 PowerShell 命令都按 `npm.cmd` 书写。

### 7.1b 推荐：一键启动（自动保留全部日志）

**所有日志必须保留在 `E:\Aggrelay\logs`**（与 Ubuntu 生产 `/data/Aggrelay/logs` 严格隔离）。推荐用一键脚本启动，避免手工窗口关闭后 stdout/stderr 丢失：

```powershell
$env:AGGRELAY_DB_PASSWORD = "<LOCAL_DB_PASSWORD>"
$env:AGGRELAY_JWT_SECRET  = "<LOCAL_JWT_SECRET_32B_PLUS>"
powershell -NoProfile -ExecutionPolicy Bypass -File E:\Aggrelay\scripts\windows\start-local.ps1
```

停止：`powershell -NoProfile -ExecutionPolicy Bypass -File E:\Aggrelay\scripts\windows\start-local.ps1 -Stop`（只停本机 API / Vite，不影响 PG 服务）。

脚本先建齐全部分类目录，再后台启动 API 并打印窗口 B 的 Vite 命令；stdout/stderr 按每次启动的时间戳独立保存，绝不覆盖历史：

| 日志来源 | 位置 |
| --- | --- |
| Go API 业务结构化日志（logx） | `E:\Aggrelay\logs\app\access.log`、`error.log`、`severe.log`、`slow.log`、`stat.log`（按日轮转，保留 14 天） |
| Go API 启动 stdout / stderr 与编译错误 | `E:\Aggrelay\logs\app\api.stdout-<时间戳>.log`、`api.stderr-<时间戳>.log` |
| Vite 开发服务器全部输出 | `E:\Aggrelay\logs\web\vite-<时间戳>.log`（窗口 B 用 `*>` 重定向） |
| 本机 PostgreSQL 18.7 日志 | `E:\Aggrelay\logs\postgres\postgresql-YYYY-MM-DD.log` |

本机 PG18.7 日志根已通过 `ALTER SYSTEM SET log_directory = 'E:\Aggrelay\logs\postgres'` 生效（无需重启）。重装 PG 后若需重新指向，在 `psql` 中执行：

```sql
ALTER SYSTEM SET log_directory = 'E:\Aggrelay\logs\postgres';
ALTER SYSTEM SET log_filename = 'postgresql-%Y-%m-%d.log';
SELECT pg_reload_conf();
```

> **为什么 Vite 在窗口 B 前台运行**：Windows 上 esbuild 子进程需要真实控制台，后台隐藏进程启动会报 `Error: The service was stopped: write EPIPE`。前台 `*>` 重定向把全部输出落入 `E:\Aggrelay\logs\web`；若本机 esbuild 对重定向管道仍报 EPIPE，按 §11 排错表重建 `node_modules` 后重试。

### 7.2 窗口 A：启动后端 API

在 `PS E:\Aggrelay>` 下**整段复制粘贴**（PowerShell 支持多行粘贴）：

```powershell
Set-Location -Path 'E:\Aggrelay'
$env:PATH = "D:\Program Files\Go\bin;$env:PATH"
$env:AGGRELAY_DB_PASSWORD = "<LOCAL_DB_PASSWORD>"
$env:AGGRELAY_JWT_SECRET  = "<LOCAL_JWT_SECRET_32B_PLUS>"

go run ./cmd/aggrelay-api -config configs/aggrelay-api.local.yaml
```

- 第一次会先编译，等十几秒到一分钟；之后 `go run` 复用缓存，快很多。
- `-config` 必须指向 `configs/aggrelay-api.local.yaml`，**不要**用 `configs/profiles/l1.yaml`（原因见 §5）。
- 两个环境变量缺一不可：`config.Load` 会 fail-fast 报「数据库密码环境变量 AGGRELAY_DB_PASSWORD 未设置」或「JWT 密钥至少 32 字节」。

期望看到（启动信息同时显示在窗口并写入 `E:\Aggrelay\logs\app\access.log`，JSON 格式，顺序大致如下）：

```
启动档位=l1 目标=2C/4096MiB ...
已注册模块 15 个，运行时启用 10 个 ...
版本核对通过：Go Universal Admin 2.0.0，已应用迁移 35 条
已注册普通路由 92 条、流式路由 2 条
HTTP 服务启动中: 127.0.0.1:8080
```

看到 `HTTP 服务启动中: 127.0.0.1:8080` 即成功。**这个窗口保持开着，不要按 `Ctrl+C`，也不要关掉。**

### 7.3 窗口 B：启动前端 Vite

另开一个 PowerShell 窗口，同样整段粘贴（`*>` 把 stdout/stderr 全部落盘到 `E:\Aggrelay\logs\web`，不覆盖历史）：

```powershell
Set-Location -Path 'E:\Aggrelay\web'
npm.cmd run dev *> "E:\Aggrelay\logs\web\vite-$(Get-Date -Format 'yyyy-MM-dd-HHmmss').log"
```

（`npm.cmd run dev` 等价于 `vite`；**不要**写成 `npm run dev`，原因见 §7.1 的执行策略说明。Vite/esbuild 必须前台运行，原因见 §7.1b 说明。）

**如果报 `'vite' 不是内部或外部命令`**：说明 `web/node_modules` 是残缺的（缺 `.bin` 或 `vite/bin/vite.js`），`npm` 找不到要注入 PATH 的可执行文件。本机环境曾多次把它回滚为 49 包的残缺壳体，此时需要重建依赖。

> ⚠️ **重装前必须先停前端窗口（XP-13 门禁锁定）**：`npm ci` 会按 `package-lock.json` **删掉并重装整个 `node_modules`**。只要窗口 B 的 Vite 还在跑，它派生的 `esbuild.exe` 正被进程持有，Windows 就拒绝删除，报
> `npm error code EPERM` / `syscall unlink` / `errno -4048` / `...\@esbuild\win32-x64\esbuild.exe`。
> **这不是权限不足，也不是杀毒软件**，用管理员身份再跑一次同样失败。正确顺序：**先到窗口 B 按 `Ctrl+C` 停掉 Vite → 再 `npm.cmd ci` → 再 `npm.cmd run dev`**。

推荐用一键脚本自动完成「停占用进程 + 重装 + 校验」：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File E:\Aggrelay\scripts\windows\reinstall-web-deps.ps1
```

`powershell -ExecutionPolicy Bypass` 只对这一条命令生效，**不修改系统执行策略**；直接写 `& .\scripts\windows\reinstall-web-deps.ps1` 会被本机默认策略拦下（原因同 §7.1 的 `npm.ps1`）。脚本只清理命令行含 `E:\Aggrelay\web` 的 node/esbuild 进程与 5173 监听者，不触碰 WorkBuddy 自身或其他项目的进程。

手工等价做法：

```powershell
# 先到窗口 B 按 Ctrl+C 停 Vite，确认 5173 不再监听
netstat -ano | findstr :5173
Set-Location -Path 'E:\Aggrelay\web'
npm.cmd ci          # 约几分钟，需公网可达 registry.npmjs.org
npm.cmd run dev
```

`npm ci` 会按 `package-lock.json` 删掉并重装整个 `node_modules`，不要手动往里拷文件。日常启动（§8 速查表）**不需要**跑 `npm ci`；只有依赖残缺、`package-lock.json` 变化或换机器时才需要。

> **共享文件不绑定任何云厂商镜像（XP-10 门禁锁定）**：`web/package-lock.json` 是 **Windows 本机、Ubuntu 生产、GitHub Actions CI 三方共用**的文件。`npm ci` 严格按它的 `resolved` 字段下载，**改 `npm config set registry` 对它无效**。本机曾因 lock 里混入 129 条 `http://mirrors.tencentyun.com/npm/`（腾讯云**内网**镜像，仅 VPC 内可解析）而报 `getaddrinfo ENOTFOUND`，装不完依赖进而 `vite` 命令缺失。中间若只改成腾讯云公网镜像，虽修好本机，却仍把生产/CI 绑到同一家云，属于「本机改动影响生产」。最终把 241 条 `resolved` **全部统一为官方 `https://registry.npmjs.org/`**（`integrity` 校验值与版本号不变，实测本机 `npm ci` 成功 194 包 / 3 分钟），三方都不依赖镜像。若以后再遇到内网域名，先查 lock 的 `resolved`，不要用 `--registry` 或 `--replace-registry-host` 硬绕 —— 前者不生效，后者会因路径前缀 `/npm/` 不匹配而 404；加速应放在各自机器的代理/DNS 层，不写进仓库。

期望看到：

```
  VITE v...  ready in ... ms
  ➜  Local:   http://localhost:5173/
```

看到 `Local: http://localhost:5173/` 即成功。**这个窗口也保持开着。** Vite 会把 `/api`、`/healthz`、`/readyz`、`/metrics` 转发到 `http://127.0.0.1:8080`（链路见 §2）。

### 7.4 临时窗口：确认链路通了（可选但推荐）

再开一个窗口（用完可以关），执行：

```powershell
curl.exe -i http://127.0.0.1:8080/healthz        # 200，直连 API
curl.exe -i http://127.0.0.1:8080/readyz         # 200，数据库为必需依赖
curl.exe -i http://127.0.0.1:5173/healthz        # 200，经 Vite 代理转发
curl.exe -X POST http://127.0.0.1:5173/api/v1/auth/login `
  -H "Content-Type: application/json" `
  -d '{"username":"admin","password":"<LOCAL_ADMIN_PASSWORD>"}'
```

最后一条应返回 `200` 和 `{"token":"...","token_type":"Bearer",...}`，即后端就绪。只有一个租户时不需要传 `tenant_id` / `tenant_slug`；多租户场景登录会要求提供组织代码。

> PowerShell 里**必须写 `curl.exe`**：`curl` 是 `Invoke-WebRequest` 的别名，参数完全不同。反引号 `` ` `` 是 PowerShell 的续行符，写成一行也可以不带它；JSON 用**单引号**包住，里面的双引号才会原样传给 curl。CMD 下的差异见 §7.7。

### 7.5 打开浏览器

地址栏输入 `http://localhost:5173`（必须用 `localhost`，别用带点的自定义域名），用 `admin` / `<LOCAL_ADMIN_PASSWORD>` 登录。

页面出现「测试环境」徽标是预期行为（判定内核见 §2），只影响 UI，不参与权限或数据决策。

### 7.6 第一次运行 / 换机器时，前面还要补哪些步骤

本机当前**已经完成**以下一次性步骤（证据见 §12 实测记录），所以日常直接跳到 §7.1。若数据库被清空、换机器或重新克隆仓库，按下面顺序补做，**顺序不能颠倒**：

| 顺序 | 做什么                              | 在哪个目录 / 窗口        | 依据          |
| -- | -------------------------------- | ----------------- | ----------- |
| 1  | 确认 PG18.7 服务与版本                  | 任意 PowerShell     | §3          |
| 2  | 创建角色与数据库（`-v db_locale=C`）       | `PS E:\Aggrelay>` | §4.1        |
| 3  | 按序执行 `02`～`08` 七个基线文件            | `PS E:\Aggrelay>` | §4.2        |
| 4  | `verify.sql` 结构验收，必须 `VERIFY_OK` | `PS E:\Aggrelay>` | §4.3        |
| 5  | 设置 §5 的两个环境变量（仅当前窗口有效）           | 窗口 A              | §5          |
| 6  | 引导首个管理员                          | `PS E:\Aggrelay>` | §6          |
| 7  | 启动后端 → 启动前端                      | 窗口 A → 窗口 B       | §7.2 / §7.3 |

第 6 步的完整命令（在 `E:\Aggrelay`，PowerShell）：

```powershell
Set-Location -Path 'E:\Aggrelay'
$env:PATH = "D:\Program Files\Go\bin;$env:PATH"
'<LOCAL_ADMIN_PASSWORD>' | go run ./cmd/aggrelay-bootstrap `
  -config configs/aggrelay-api.local.yaml `
  -tenant 00000000-0000-0000-0000-000000000001 `
  -username admin -role admin -password-stdin
```

期望 `引导完成：... username=admin role=admin 新建用户=true 授权数=70`。

> **关键顺序**：bootstrap 会进程外写 `casbin_rule`，必须「建库 → 引导 → 启动 API」。若 API 已经在跑，引导后要回到窗口 A 按 `Ctrl+C` 再重新执行 §7.2，否则内存策略未同步，出现 `/auth/me` 角色为空、新端点 403。

### 7.7 如果只能用 CMD

CMD 也能跑，但**引号与续行符不同**。窗口 A：

```bat
cd /d E:\Aggrelay
set "PATH=D:\Program Files\Go\bin;%PATH%"
set AGGRELAY_DB_PASSWORD=<LOCAL_DB_PASSWORD>
set AGGRELAY_JWT_SECRET=<LOCAL_JWT_SECRET_32B_PLUS>
go run ./cmd/aggrelay-api -config configs/aggrelay-api.local.yaml
```

窗口 B：

```bat
cd /d E:\Aggrelay\web
npm run dev
```

差异清单：

| 项             | PowerShell                                    | CMD                  |
| ------------- | --------------------------------------------- | -------------------- |
| 切目录（跨盘符）      | `Set-Location -Path 'E:\Aggrelay'`            | `cd /d E:\Aggrelay`  |
| 环境变量          | `$env:NAME = "值"`                             | `set "NAME=值"`       |
| 续行符           | 反引号 `` ` ``                                   | `^`                  |
| HTTP 验证       | `curl.exe ...`（`curl` 是别名）                    | `curl ...` 就是真 curl  |
| 带 JSON 的 `-d` | 单引号包住即可                                       | 双引号需层层转义，容易出错        |
| npm / npx     | 写 `npm.cmd` / `npx.cmd`（否则 `npm.ps1` 被执行策略拦下） | 直接写 `npm` / `npx` 即可 |

CMD 下**不要**硬拼 `-d "{\"username\":...}"` 的转义，登录验证直接用浏览器，或改用 PowerShell 的 `Invoke-RestMethod`：

```powershell
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:5173/api/v1/auth/login `
  -ContentType "application/json" `
  -Body '{"username":"admin","password":"<LOCAL_ADMIN_PASSWORD>"}'
```

其余章节（§3 的 `Get-Service`、§4 的 `psql`、§9 的门禁）都以 PowerShell 为准。

---

## 8. 日常启动速查（贴在最顺手的地方）

**已经建好库、装好依赖时，从开机到能打开页面只需要这些：**

| 窗口    | 工作目录              | 依次输入的命令                                                                                                                                                                                                                                                                | 期望结果                                |
| ----- | ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------- |
| A（后端） | `E:\Aggrelay`     | `$env:PATH = "D:\Program Files\Go\bin;$env:PATH"`<br />`$env:AGGRELAY_DB_PASSWORD = "<LOCAL_DB_PASSWORD>"`<br />`$env:AGGRELAY_JWT_SECRET = "<LOCAL_JWT_SECRET_32B_PLUS>"`<br />`go run ./cmd/aggrelay-api -config configs/aggrelay-api.local.yaml` | `HTTP 服务启动中: 127.0.0.1:8080`        |
| B（前端） | `E:\Aggrelay\web` | `npm.cmd run dev`                                                                                                                                                                                                                                                      | `Local: http://localhost:5173/`     |
| 浏览器   | —                 | `http://localhost:5173`                                                                                                                                                                                                                                                | `admin` / `<LOCAL_ADMIN_PASSWORD>` |

**按场景判断要不要重启：**

| 场景                                      | 动作                                                     |
| --------------------------------------- | ------------------------------------------------------ |
| 改了 Go 代码                                | 窗口 A 按 `Ctrl+C`，重新执行 §7.2（`go run` 会重新编译）。窗口 B 不用动。    |
| 改了前端代码                                  | 什么都不用做，Vite 热更新自动生效；只有改 `vite.config.js` 或依赖才需要重启窗口 B。 |
| 改了 `configs/aggrelay-api.local.yaml`    | 重启窗口 A；配置只在启动时加载。                                      |
| 重新跑了 `aggrelay-bootstrap` 或改了 Casbin 策略 | **必须**重启窗口 A，否则内存策略不同步（见 §6、§11）。                      |
| 电脑重启 / 关过 PowerShell 窗口                 | 两个窗口的环境变量都已丢失，按上表重新设置并启动。                              |
| 想停掉全部                                   | 窗口 A、B 各按一次 `Ctrl+C`（后端会走优雅关闭）；PG18.7 服务常驻不用停，详见 §10。  |

> 本机 `admin` 的 `must_change_password` 为 `f`（不会强制改密），但 `<LOCAL_ADMIN_PASSWORD>` 只是本机测试口令；上线到 Ubuntu 22.04.5 时必须重新 bootstrap 一个强口令，不要沿用。
>
> 生产构建另用 `npm.cmd run build`（输出 `web/dist`）或 `npm.cmd run build:secure`；本机开发用 `npm.cmd run dev` 即可，不需要 Nginx 托管静态文件。Vite 代理转发是否生效，用 §7.4 的 `curl.exe -i http://127.0.0.1:5173/healthz` 验证（200 即通）。

---

## 9. 日常改代码后的回归

```powershell
# 在仓库根目录
gofmt -l cmd internal tests          # 应为空
go build ./...
go vet ./...
go test -count=1 ./...
node --test "tests/gates/*.test.mjs" "tests/*.test.mjs" "tests/web/*.test.mjs"
```

或用 `make gates`（Makefile 已把 glob 加引号交给 Node 展开，PowerShell / cmd / Ubuntu 行为一致）。当前基线 **179/179 全绿**，含 G17（数据库基线）、XP-01～XP-13（双平台兼容、目标版本锁定、共享依赖源中立、本机/生产隔离、版本矩阵契合、本机依赖重装隔离）门禁。

前端构建校验：`cd web; npx.cmd vite build`（PowerShell 下同样要用 `npx.cmd`，见 §7.1）。

> `go test -race` 在本机不可用（无 C 编译器、`CGO_ENABLED=0`），需在 Ubuntu 或 CI 上跑，非代码失败。

---

## 10. 停止与清理

- 后端：在 API 窗口按 `Ctrl+C`，应用会走优雅关闭（关闭顺序与超时由 `App.ShutdownTimeoutMs` 控制）。
- 前端：在 Vite 窗口按 `Ctrl+C`。
- 数据库：Windows 服务 `postgresql-x64-18` 常驻，不需要也不建议为本指南停止；确需重启见 §3。
- 数据保留：`D:\Program Files\PostgreSQL\18\data`（库）、`E:\Aggrelay\data\files`（本地文件存储，由 `FileStorage.RootDir` 指定，已被 `.gitignore` 忽略）。删除它们等于清空本机测试数据。

---


## 11. 排错速查（均为本机实测遇到过的问题）

| 现象                                                                    | 原因                                                                    | 处理                                                                                     |
| --------------------------------------------------------------------- | --------------------------------------------------------------------- | -------------------------------------------------------------------------------------- |
| `invalid LC_COLLATE locale name: "C.UTF-8"`                           | Windows PG 无该 locale                                                  | 建库加 `-v db_locale=C`（已由 XP-08 门禁锁定）                                                    |
| `\ir: ... No such file or directory`，但文件确实存在                          | Windows 版 psql 的 `\ir` 不解析中文文件名                                       | 按 §4.2 逐个 `-f` 执行，不用 `install.sql`                                                     |
| `ERROR: column "check" / "references" of relation ... does not exist` | 生成器把 CHECK / REFERENCES 约束关键字误当成列名写进 `COMMENT ON COLUMN`              | 本轮已删除 18 条无效注释，G17-12 门禁校验「列注释必须指向真实列」                                                 |
| `数据库密码环境变量 AGGRELAY_DB_PASSWORD 未设置`                                  | 新窗口未设环境变量                                                             | 按 §5 重新设置                                                                              |
| `JWT 密钥至少 32 字节`                                                      | 密钥太短                                                                  | 换更长的随机串                                                                                |
| `监听地址 127.0.0.1:8080 失败，端口可能被占用`                                      | 端口被占                                                                  | `netstat -ano \| findstr :8080` 找 PID 后结束，或改 `Port` 并同步 `VITE_API_TARGET`              |
| 启动即报日志初始化失败                                                           | 用了档位配置的 `Log.Mode: file` + Linux 路径 `/data/Aggrelay/logs/app`             | 用 `configs/aggrelay-api.local.yaml`（`E:\Aggrelay\logs\app`），并确认该目录已存在                    |
| `connection refused ... :6432`                                        | 用了 `l2` 的 PgBouncer 端口                                                | 本机直连 5433                                                                              |
| `connection refused ... :5432`                                        | 本机 PG18.7 安装时端口设为 5433，不是 5432                                        | 所有 `psql` 与本地配置统一用 5433                                                                |
| `password authentication failed for user "postgres"`                  | 未给超级用户会话传口令                                                           | 按 §3 设 `$env:PGPASSWORD`（口令不写进仓库）                                                      |
| `/auth/me` 角色为空、新端点 403                                               | bootstrap 后未重启 API（内存 Casbin 未同步）                                     | 重启 API                                                                                 |
| `aggrelay-migrate` 报「已应用但文件内容已变化」                                     | SQL 换行被转换或迁移被改写                                                       | 不要改已应用迁移；检查 `.gitattributes` 的 `*.sql -text` 与工作区换行                                    |
| `Cannot find module` / Vite 起不来                                       | `node_modules` 缺失                                                     | `cd web; npm.cmd ci`                                                                   |
| `'vite' 不是内部或外部命令，也不是可运行的程序`                                          | `web/node_modules` 残缺（本机可能反复回滚为 49 包壳体）：`.bin` 或 `vite/bin/vite.js` 不存在，`npm` 无从注入 PATH | `cd web; npm.cmd ci` 重装后再 `npm.cmd run dev`，见 §7.3；开机后建议先跑一次                       |
| `npm error code ENOTFOUND` / `getaddrinfo ENOTFOUND mirrors.tencentyun.com` | lock 的 `resolved` 固化了腾讯云**内网**镜像，本机不在 VPC 内无法解析；改 registry 无效 | 本轮已把 241 条 resolved 统一为官方 `registry.npmjs.org`，由 XP-10 门禁锁定；见 §7.3 |
| `npm error code EPERM` / `syscall unlink` / `errno -4048` / `esbuild.exe` | **窗口 B 的 Vite 仍在运行**，`esbuild.exe` 被进程持有，`npm ci` 删不掉整个 `node_modules`；与管理员权限、杀毒软件无关 | 先到窗口 B 按 `Ctrl+C` 停 Vite，再执行 §7.3 的一键脚本 `reinstall-web-deps.ps1`；不要以管理员身份硬绕，见 §7.3 |
| `npm : 无法加载文件 ...\npm.ps1，因为在此系统上禁止运行脚本`                              | PowerShell 执行策略默认禁止脚本，`npm` 解析到 `npm.ps1`                             | 一律写 `npm.cmd`（`npx` 同理）；或 `Set-ExecutionPolicy -Scope CurrentUser RemoteSigned`，见 §7.1 |
| `go : 无法将"go"项识别为 cmdlet...`                                          | Go 不在 PATH，且新窗口没执行 §7.1 的 PATH 设置                                     | 先执行 `$env:PATH = "D:\Program Files\Go\bin;$env:PATH"`                                  |
| `Invoke-WebRequest : 无法绑定参数...` / `curl -i` 报参数错误                     | PowerShell 里 `curl` 是 `Invoke-WebRequest` 的别名                         | 写全 `curl.exe`，见 §7.4                                                                   |
| `Set-Location : 找不到路径 /d` 或 `cd /d ...` 报错                            | 把 CMD 的 `/d` 写法带进了 PowerShell                                         | 用 `Set-Location -Path 'E:\Aggrelay'`，见 §7.7                                            |
| `go run` 报找不到 `./cmd/aggrelay-api` 或配置文件                              | 当前目录不是 `E:\Aggrelay`（相对路径全失效）                                         | `Set-Location -Path 'E:\Aggrelay'` 后再执行，见 §7.0                                         |
| 启动时报 8080/5173 已被占用                                                   | 上一轮的常驻窗口还在跑                                                           | 不要重复启动，直接访问 `http://localhost:5173`；或到旧窗口 `Ctrl+C`，见 §7.1                              |

---

## 12. 实测记录（2026-12-23，本机 Windows）

| 步骤                                                       | 结果                                                                                           |
| -------------------------------------------------------- | -------------------------------------------------------------------------------------------- |
| 本机 `postgresql-x64-18` 服务（EDB 18.7-4，端口 5433）            | `psql --version` 为 18.7；`select version()` 为 PostgreSQL 18.7；业务库 `C`/`C`/UTF8、`timezone=UTC` |
| `01_创建数据库.sql` 带 `-v db_locale=C`                        | `CREATE ROLE` / `CREATE DATABASE` / `ALTER DATABASE` / `REVOKE` / `GRANT` / `COMMENT` 全部成功   |
| 逐个 `-f` 执行 `02`～`08` 七个基线文件                              | 全部 `rc=0` / `COMMIT`                                                                         |
| `verify.sql`（PG18.7）                                     | `=== VERIFY_OK：全部结构、数据、脱敏与约束断言通过 ===`，台账 35 行；结构 46 表 / 118 索引 / 589 约束                      |
| `aggrelay-bootstrap`                                     | 新建 `admin`，授权数 70                                                                            |
| `aggrelay-api` 本机配置启动                                    | `l1` 档、10 个模块启用、92 条普通路由、`127.0.0.1:8080` 监听                                                 |
| `/healthz`、`/readyz`                                     | 均 200                                                                                        |
| 直接 POST `/api/v1/auth/login`                             | 200，返回 Bearer token                                                                          |
| Vite 开发服务器 + 代理                                          | 首页 200；`/healthz` 与 `/api/v1/auth/login` 经 5173 代理均 200                                      |
| PowerShell 下 `npm.cmd` / `npx.cmd` 可用性                   | 均正常（`npm.cmd --version` = 10.9.9）；裸 `npm` / `npx` 被执行策略拦下，故 §7 统一用 `.cmd` 写法                 |
| §7 的两窗口启动流程（后端 `go run` + 前端 `npm.cmd run dev`）          | 两窗口前台常驻，服务持续可用；`Ctrl+C` 走优雅关闭                                                                |
| `web/package-lock.json` 三方共用源统一 + `npm.cmd ci`               | 241 条 `resolved` 全部统一为官方 `registry.npmjs.org`（不绑定内网/厂商镜像）；`npm ci` 成功（194 包 / 3 分钟），`.bin` 与 `vite/bin/vite.js` 恢复，CI 与生产安装路径不变 |
| `EPERM unlink esbuild.exe` 复现与根治                            | Vite 运行时执行 `npm ci` 稳定复现 `EPERM / errno -4048`；停掉占用进程后 `npm ci` 立即成功。新增 `scripts/windows/reinstall-web-deps.ps1`，在「Vite 正在跑」的真实场景下实测：自动停 2 个进程 → 194 包重装成功 → `.bin/vite.cmd` 与 `vite/bin/vite.js` 校验通过 |
| 全量门禁与契约测试                                                | **179/179 通过**（含 XP-09 版本锁定、XP-10 依赖源中立、XP-11 隔离、XP-12 版本矩阵契合、XP-13 本机依赖重装隔离）          |
| `go build ./...`、`go vet ./...`、`go test -count=1 ./...` | 全通过（42 包）                                                                                    |
| `GOOS=linux` 交叉编译 / vet / 测试包编译                          | 通过（保证 Ubuntu 侧不受本轮改动影响）                                                                      |

**证据边界**：本机实测覆盖到「浏览器打开 localhost 前的全部后端与代理链路」；浏览器内的交互 E2E、Ubuntu 上的 systemd / Nginx / PgBouncer / Redis / TLS / 正式域名访问，仍按[生产部署指南](生产部署指南.md)与 CI 验证，不在本指南范围内。跨版本差异由 XP 系列门禁与 `.gitattributes` 持续约束；目标版本以[版本策略 §5](../architecture/版本策略.md)为唯一事实源，历史 PG16 验证报告保留原证据不改写。

---

## 13. 上线前仍要与生产对齐的事项

1. 生产库 `schema_migrations` 的 checksum 必须与修复后的 `sql/08_迁移版本台账.sql` 一致（`0010_tasks` 为 LF 权威哈希）；若为旧 CRLF 哈希，按运维流程核准备案后再处理，不要直接改迁移文件。
2. 生产用 `l2` 档 + PgBouncer 6432 + Redis + Nginx + 域名/TLS + `/data/Aggrelay/logs/<类别>/` 文件日志，与本机的 `l1`/`E:\Aggrelay\logs`/5433 不同，切换时逐项核对[原生配置模板说明](原生配置模板说明.md)。
3. 本机 `C.UTF-8` → `C` 的 locale 差异只影响 Windows 建库；Ubuntu 保持默认 `C.UTF-8`，无需改动。本机 PG18 服务端口为 5433，生产 Ubuntu 端口为 5432，切换时按[生产部署指南](生产部署指南.md)逐项核对。
4. **生产机 PostgreSQL 18 的安装尚未实机验证**：`postgresql-18` / `postgresql-client-18` 的 PGDG 源安装、`/etc/postgresql/18/main` 配置目录与 `postgresql@18-main` systemd 单元已在文档与模板中更新，但上线前必须按[生产部署指南 §4](生产部署指南.md)在真实 Ubuntu 22.04.5 上完整回放迁移、备份恢复与端到端。
