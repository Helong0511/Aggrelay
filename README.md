# Aggrelay

Aggrelay 是面向 4 核 CPU、8GB 内存、100GB 磁盘单机设计的 Go Web 后台管理框架项目，已在 Ubuntu 22.04.5 LTS 生产服务器完成部署验证。

> 当前状态：已完成生产部署验证。目标单机为 Ubuntu 22.04.5 LTS（4 vCPU / 3.6GB RAM / 50GB），部署根目录 `/data/Aggrelay`；PostgreSQL 16、PgBouncer、Redis 7.4、Nginx 与 aggrelay-api 均已配置运行（该生产部署为历史验证记录；项目目标版本已升级为 PostgreSQL 18.7，生产机升级待执行，见[版本策略 §5](docs/architecture/版本策略.md)）。阶段 1～5 全部能力（认证、租户 RBAC、登录限流与熔断、并发保护、幂等、安全事件、文件中心、任务中心、事件中心/Webhook、通知中心）已通过本机编译、测试、静态门禁与真实依赖集成验证。**母版仓库不固化真实生产 IP、域名与凭据**，实际部署信息与运维台账由派生平台在内部系统维护；完整的生产部署步骤见[生产部署指南](docs/deployment/生产部署指南.md)。

## 当前边界

- 全项目禁止使用 Docker、Docker Compose 或容器作为运行前提。
- 单机架构存在单点故障，不承诺自动高可用、零停机或无损容灾。
- 生产部署根目录固定为 `/data/Aggrelay`：二进制、文件存储、备份与**全部项目日志**位于该目录；配置、秘密与证书位于 `/etc/aggrelay`。日志统一在 `/data/Aggrelay/logs/` 下按类别分目录（`app` / `nginx` / `redis` / `postgres` / `pgbouncer` / `backup` / `audit` / `migrate`）；`/data` 必须是已挂载的数据盘。查看方法见[生产部署指南 · 日志](docs/deployment/生产部署指南.md#174-日志位置与查看方法)。

## 四档母版（Profile）

同一套代码通过配置裁剪出四个档位；`Profile` 省略时等价于 `l2`，原有配置无需修改。

| 档位 | 目标硬件 | 形态 | 配置文件 |
|---|---|---|---|
| `l1` | 2 核 4G | 单进程 + 本地 PostgreSQL + Nginx，关闭 PgBouncer/Redis 与重后台模块 | `configs/profiles/l1.yaml` |
| `l2` | 4 核 8G | 原始基线，全组件同机、全功能 | `configs/profiles/l2.yaml` |
| `l3` | 8～16 核 / 16～32G | 组件分离、参数放大 | `configs/profiles/l3.yaml` |
| `l4` | 多节点 | Redis Cluster、PG 读写分离、多应用实例 | `configs/profiles/l4.yaml` |

三组配置抽象：

- `Profile` 决定运行时上限与默认功能集，定义见 `internal/profile`，部署预算见 `configs/resource-budget.json` 的 `profiles` 段。
- `Features` 用显式布尔覆盖档位默认，控制路由注册与后台任务；认证、RBAC、用户、审计、健康与指标属于核心，始终启用。
- `Adapters` 选择实现：`Cache`（none / redis-single / redis-sentinel / redis-cluster）、`Limiter`（local / redis）、`Database`（single / readwrite-split）、`Storage`、`WorkerCoordinator`。
- `Network.BindMode`（loopback / private / any）控制监听与依赖地址边界；`l3`/`l4` 自动允许非回环依赖。

`Storage=object` 与 `WorkerCoordinator=pg-advisory` 属于 S4 阶段能力，当前配置会明确拒绝启动，不会静默退化。完整设计与差距分析见[标准母版化评估与分级蓝图](docs/architecture/标准母版化评估与分级蓝图.md)。

```bash
AGGRELAY_DB_PASSWORD=... AGGRELAY_JWT_SECRET=... \
  ./bin/aggrelay-api -config /etc/aggrelay/l1.yaml
```

## 多区域与部署加固

- `I18n` 配置段控制语言与时区：内置 `zh-CN` / `en`，遵循 BCP 47、RFC 4647 与 IANA TZDB；整段省略时响应与原始中文基线完全等价。规范见[多区域适配规范](docs/standards/多区域适配规范.md)。
- 加固构建：`make verify-deps` → `make secure-build` → `make verify-artifacts`（部署前只读校验，失败即阻断）。产物含 `SHA256SUMS`、`BUILD-INFO.txt`、`SBOM.json` 与带外摘要 `CHECKSUM-ANCHOR.txt`；**部署方必须从制品仓库之外取得摘要**，以 `EXPECTED_DIGEST=<hex> make verify-artifacts` 传入，否则严格模式返回退出码 3。对外分发再叠加 `make sign-artifacts` / `make verify-signatures` 与发布工作流 provenance。能力边界与未完成项见[部署安全与代码保护规范](docs/standards/部署安全与代码保护规范.md)。
- 未完成功能点、边界处理与预留能力的分层清单见[2026-12-06 多区域与安全加固及遗留项全量评估](docs/reports/verification/20261206-多区域与安全加固及遗留项全量评估.md)；本轮补全结果与逐条状态见[2026-12-06 遗留项补全完成度评估](docs/reports/verification/20261206-遗留项补全完成度评估.md)。

## 前端（同仓）

Vue 3 + Vite + Element Plus 管理前端已并入仓库内的 `web/` 子目录，不再是独立仓库；被取代的 `deploy/web/index.html` 单文件登录页已删除，登录能力由 `web/src/views/Login.vue` 提供。

```bash
cd web
npm ci                 # 可复现安装
npm run dev            # 本地开发，API 默认代理到 127.0.0.1:8080
npm run build          # 生产构建，输出到 dist/
npm run build:secure   # 构建 + 业务 chunk 混淆，部署使用
```

- 联调远端 API：`VITE_API_TARGET=https://your-host npm run dev`；正式环境域名用 `VITE_PROD_HOSTS`（逗号分隔）在构建期注入，母版不写死任何部署域名。
- 「测试环境」徽标**仅在 Windows 浏览器 + 无域名的本机回环地址**（`localhost` / `127.*` / `::1`）显示；测试服务器（IP 访问）、正式域名、移动端 / 非 Windows 客户端一律不显示。判定内核 `web/src/utils/env-core.js` 可在 CI 无前端依赖下真实执行，由 G7-09 判定矩阵锁定；该标记只影响 UI，不参与权限 / API / 数据决策，详见[跨浏览器与移动端兼容规范](docs/standards/跨浏览器与移动端兼容规范.md)第 6 节。
- 移动端回归脚本 `mobile_test.cjs` 由环境变量提供凭据与目标：`AGGRELAY_TEST_USER` / `AGGRELAY_TEST_PASSWORD` / `AGGRELAY_WEB_BASE_URL` / `AGGRELAY_EDGE_PATH`；脚本不含内置口令，缺少口令会直接退出。
- `.gitignore` 已忽略 `node_modules/`、`dist/`、`dist-secure.tar.gz` 与前端回归产物 `web/shots/`。
- 全站文案以中文源文案为稳定键（`web/src/i18n/text-catalog.js`，503 键），业务视图与工具模块统一经 `t()` / `$t()`；语言契约与后端 `internal/i18n` 对齐，模块顶层文案延迟求值，G8 门禁覆盖全站迁移与运行时查找内核。**浏览器级桌面 / 移动 / RTL 伪语言回归仍未执行**，详见[多区域适配规范](docs/standards/多区域适配规范.md)。
- 用户主体模型与扩展能力（阶段 9）：平台用户（用户 / 管理员 / 财务 / 营运 / 操作员）与代理 / 客户 / 下游统统归 `users` 表管理，`subject_type` 只作分类，角色只描述权限；用户可配置主体类型、上级归属、外部编号与扩展属性，谷歌验证码支持密钥生成 / 首次验证 / 日常验证 / 开关 / 强制重置 / 登录二步，并可登记其它平台授权登录信息与公开资料。全部设置事务化并同事务写审计，G16 门禁锁定不变性，详见[用户主体类型与扩展能力规范](docs/standards/用户主体类型与扩展能力规范.md)。
- 全量数据库基线（阶段 10）：`sql/` 目录提供真实标准平台所需的完整建库 SQL —— `CREATE DATABASE` / `CREATE ROLE`、22 张表的全部字段、23 个追加约束、47 个索引、1 个触发器函数与 11 个 `BEFORE UPDATE` 数据库事件、6 个脱敏只读视图、初始化数据、迁移版本 SHA-256 台账，以及 `install.sql` 一键安装与 `verify.sql` 结构验收。全部 DDL 由 `deploy/migrations/0001~0019` 事实源推导或逐字提取，G17 门禁实时比对表/索引/视图/约束/事件集合与 `schema_migrations` 校验和，禁止形成第二套 schema。完整使用方法与 SQL 语句见[全量数据库基线与创建方法](sql/README.md)。
- 跨浏览器与移动端：全站禁用 `unload` / `beforeunload`，生命周期统一走 `pagehide` / `visibilitychange`；浏览器扩展注入的错误由 `web/src/utils/runtime-guard.js` 隔离出业务错误通道；移动端补齐 `viewport-fit=cover`、`env(safe-area-inset-*)` 与字号稳定；Nginx 与 API 的 `Permissions-Policy` 逐字一致，由 G11 门禁锁定。**真机 / 浏览器级回归仍未执行**，详见[跨浏览器与移动端兼容规范](docs/standards/跨浏览器与移动端兼容规范.md)。
- 并发、缓存与分页：键集游标（严格 `<` + `(created_at, id)` 唯一排序键 + 微秒精度 + 查询条件指纹）取代 OFFSET，六个列表 API 入口校验游标绑定；连续翻页强制走主库，避免复制延迟漏数；`internal/cache/guard.go` 提供空值缓存 / singleflight / TTL 抖动 / 提交后失效标准件；前端 `web/src/composables/useList.js` 游标优先并带请求竞态防护。G12 / G13 门禁锁定不变量，**真实集群与压测未执行**，详见[并发、缓存与分页一致性规范](docs/standards/并发缓存与分页一致性规范.md)。
- 菜单与权限：`web/src/config/navigation.js` 是菜单、路由、守卫、面包屑、命令面板的唯一数据源；分组菜单 + `/403` 解释页替代静默跳转；`v-permission` 统一按钮级显隐；`web/src/config/permission-catalog.js` 与后端 `permitted()` 路由由 G14/G15 双向比对。**前端隐藏不是授权**，服务端 `permitted()` 仍是唯一边界。详见[前端信息架构与权限管理规范](docs/standards/前端信息架构与权限管理规范.md)。
- 用户 / 角色 / 功能全可配置（阶段 8）：`roles` 与 `permission_catalog` 表提供角色与功能点元数据（授权事实源仍是 `casbin_rule`）；用户支持显示名、邮箱、电话、语言、时区、备注、状态、改密标记、多角色与密码重置；角色支持新建、编辑、删除与权限整组替换；功能点标签/说明/分组/敏感标记/排序/展示开关可编辑。所有设置变更与批量授权在**单个数据库事务**内完成并同事务写 `audit_logs` 前后快照；写入口拒绝未登记的幽灵角色与幽灵策略。0016/0017 补齐约束、部分索引、`updated_at` 触发器与脱敏只读视图，G15 锁定四类清单同源与 Casbin p/g 列序。多实例策略同步、角色继承、SoD 与数据级权限**尚未实现**。详见[用户角色功能设置与数据库规范](docs/standards/用户角色功能设置与数据库规范.md)与[综合验证报告](docs/reports/verification/20261206-用户角色功能设置与数据库优化验证.md)。

## 文档入口

- [文档索引](docs/README.md)
- [标准母版化评估与分级蓝图](docs/architecture/标准母版化评估与分级蓝图.md)
- [生产部署指南](docs/deployment/生产部署指南.md)
- [项目现状调查](docs/architecture/项目现状调查.md)
- [版本策略](docs/architecture/版本策略.md)
- [整机资源预算](docs/deployment/整机资源预算.md)
- [数据库连接架构](docs/database/数据库连接架构.md)
- [阶段门禁](docs/standards/阶段门禁.md)
- [前端信息架构与权限管理规范](docs/standards/前端信息架构与权限管理规范.md)
- [用户角色功能设置与数据库规范](docs/standards/用户角色功能设置与数据库规范.md)
- [前端菜单与 RBAC 体验评估](docs/reports/verification/20261206-前端菜单与RBAC体验评估.md)
- [测试策略](docs/testing/测试策略.md)
- [测试入口](tests/README.md)
- [Go 服务骨架](docs/components/backend/Go服务骨架.md)
- [原生配置模板说明](docs/deployment/原生配置模板说明.md)
- [阶段 4 骨架验证报告](docs/reports/verification/20261126-阶段4骨架验证报告.md)
- [阶段 5 文件骨架验证报告](docs/reports/verification/20261127-阶段5文件骨架验证报告.md)
- [真实依赖集成与端到端验证报告](docs/reports/verification/20261128-真实依赖集成验证报告.md)
- [阶段 4 提前实施 ADR](docs/decisions/ADR-0002-阶段4提前实施.md)
- [分片上传与断点续传 ADR](docs/decisions/ADR-0003-分片上传与断点续传.md)
- [本轮验证报告](docs/reports/verification/20261126-阶段1-3验证报告.md)
- [工程总规范](提示词/Cursor_Go_4核8G高并发后台框架_官方核验完整修订版_20261120.md)

## 当前可执行检查

安装 Node.js 24 后，在仓库根目录使用 PowerShell：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/check-env.ps1
node --test "tests/gates/*.test.mjs" "tests/*.test.mjs" "tests/web/*.test.mjs"   # G1～G18 全量静态门禁与契约测试
go build ./...
go vet ./...
go test ./...
```

> 注意：Windows 本机无 cgo 工具链时 `go test -race` 不可用。本轮实测 `go env CGO_ENABLED=0`、`gcc` / `clang` 均缺失，显式 `CGO_ENABLED=1` 仍因找不到 C 编译器失败；race 检测必须在 Linux 服务器或 CI 上执行，`.github/workflows/quality.yml` 已配置该步骤。

这些命令验证文档、预算、配置模板、数据契约、全站 i18n、S4 集群能力与供应链信任链的**静态不变量**，以及 Go 编译与单元测试；不代表生产环境性能压测、真实 Sigstore 在线验签、完整 G3 或目标机加固实测通过。

数据库迁移使用 `cmd/aggrelay-migrate`，按文件名顺序幂等执行 `deploy/migrations/*.sql` 并记录到 `schema_migrations`：

```bash
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dir /data/Aggrelay/deploy/migrations -dry-run   # 只列待应用
/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dir /data/Aggrelay/deploy/migrations            # 真实执行
```

已应用的迁移文件不得修改，否则校验和不一致会拒绝执行。

## 生产部署

详见[生产部署指南](docs/deployment/生产部署指南.md)，包含从全新 Ubuntu 22.04 服务器开始的完整步骤：系统调优、Go/PostgreSQL 18.7/PgBouncer/Redis 7.4/Nginx 安装与针对 3.6GB 内存的参数配置、目录结构、秘密管理、TLS 证书、数据库迁移、管理员引导、systemd 服务、备份恢复与运维手册。

## 字符集

所有文本、脚本和配置统一使用 UTF-8。中文、特殊符号及跨平台行为必须按测试策略验证，禁止依赖系统默认字符集。
