# 阶段门禁与状态判定

更新时间：2026-11-30  
原则：没有真实证据不算完成，未执行不等于通过

## G1：现状与版本基线

必须满足：

- 仓库、工具、依赖、测试、CI 和部署现状有真实记录。
- 指定版本具有官方来源和复核日期。
- 文档为 UTF-8，内部链接有效，状态不虚构。
- Windows 环境报告脱敏且与命令输出一致。

验证：

```powershell
node --test tests/gates/docs.test.mjs
```

当前状态：2026-11-26 Windows/Node.js 24.14.0 实测 4/4 通过；CI 未执行。

## G2：整机资源设计

必须满足：

- 4核8G、100GB 磁盘有统一机器可读预算。
- 所有 MemoryMax 同达上限仍有主机余量。
- Go、PgBouncer、PostgreSQL 连接预算闭合，保留管理连接。
- Redis maxmemory 与 RSS 上限分离，Go GOMEMLIMIT 小于 MemoryMax。
- CPU、IO、文件句柄、后台队列、正常/峰值/备份/恢复场景有边界。

验证：

```powershell
node --test tests/gates/resource-budget.test.mjs
```

当前状态：2026-11-26 Windows/Node.js 24.14.0 实测 5/5 通过，仅表示设计校验通过；资源实测未执行，CI 未执行。

## G3：原生基础设施

本轮只允许生成模板并执行静态门禁：

```powershell
node --test tests/gates/config-templates.test.mjs
```

完整 G3 还必须在 Ubuntu 24.04 目标环境执行：

- `systemd-analyze verify`、`nginx -t`。
- PostgreSQL、PgBouncer、Redis 原生安装、启停、开机自启和健康检查。
- PgBouncer `SHOW POOLS`、`SHOW STATS`、`SHOW DATABASES`、`SHOW CONFIG`。
- transaction pooling 下会话状态、协议级 prepared statements、并发交错和重连测试。
- cgroup、内存、CPU、IO、文件句柄、端口暴露和组合压力检查。

当前状态：2026-11-26 模板静态门禁实测 6/6 通过。2026-12-01 已在 WSL2 Ubuntu 24.04 LTS（systemd 作为 PID 1）上原生安装并运行目标版本：PostgreSQL 16.16、PgBouncer（transaction 池 6432）、Redis 7.4.12、Nginx 1.30.8、Go 1.27.4，并以仓库生产 systemd 单元部署 Aggrelay，服务 `active`；完成 `nginx -t`、迁移、健康检查、端到端、`systemctl restart` 优雅关闭、PostgreSQL 16 备份恢复与 Redis/PostgreSQL 故障注入。**但 WSL2 不是真实独立 Ubuntu 服务器。在 WSL 上已补做：`systemd-analyze verify`（aggrelay-go / aggrelay-redis / pgbouncer / nginx 4 单元 exit 0，过程中发现并修复 systemd 255 不接受 `MiB` 后缀导致 `MemoryHigh/MemoryMax` 被静默忽略的缺陷，仓库单元后缀已统一改为 `M`）、PgBouncer `SHOW DATABASES/POOLS/STATS/CONFIG`（确认 transaction 池、`max_prepared_statements=0`、真实事务统计）、cgroup 内存限值真实生效（aggrelay-go `MemoryMax=1610612736` = 1536 MiB）、`wsl --shutdown` 冷启动后 5 个服务自动 `active`、双 API 实例经 PgBouncer 并发领取无重复通知、带载 `systemctl stop/start` 优雅关闭。仍未执行：真实独立/跨机服务器、transaction pooling 高并发下协议级 prepared statements 与连接复用压测、IO/文件句柄/组合压力、CI 托管执行。另在 WSL 完成 SIGKILL 进程硬崩溃恢复验证，期间发现并修复「领取后停在 `delivering` 且租约过期的事件无法被再次领取」的 Outbox 恢复缺陷（领取 SQL 增加过期租约回收，新增回归集成测试并在 PostgreSQL 16.16 通过），修复后滞留事件全部补投且无重复；并完成 2000 次读路径并发压测（稳定后 0 错误，p95≈135ms，WSL 资源受限不代表生产容量）。完整 G3 仍未通过，静态检查通过不等于 G3 通过。**2026-12-02 进一步按生产目录 `/data/Aggrelay` 与仓库 systemd 单元启动临时实例：二进制位于 `/data/Aggrelay/bin`，`WorkingDirectory`、`ReadWritePaths` 生效，端口 18081 的 `/healthz`、`/readyz` 均 200，`/data/Aggrelay/files` 由 `aggrelay` 用户写入成功；验证后已停止临时实例、恢复配置并删除临时目录。该结果仍属 WSL2 烟测，不替代真实独立服务器验收。**

## G4：Go 核心框架

原定仅当完整 G3 通过后开始。2026-11-26 经项目负责人决定，在 G3 受阻期间提前实施最小骨架，依据见 [ADR-0002](../decisions/ADR-0002-phase4-before-g3.md)；该豁免不改变 G3 必须实测的结论，骨架代码只能标记为「未验证可部署」。

最低闭环包括配置、日志、错误、健康检查、唯一连接池、认证、domain RBAC、多租户、审计、幂等和限流，并同步数据库迁移、OpenAPI、测试和运维文档。

至少执行：

```powershell
gofmt -w <本次Go文件>
go vet ./...
go test -race ./...
go build ./...
```

真实 PostgreSQL/PgBouncer/Redis 集成、多租户负向、故障注入和优雅关闭测试不可由 mock 替代。

当前状态：2026-11-27 骨架、认证核心、租户 RBAC（含策略数据库持久化）、登录闭环（含登录审计、Redis 共享限流与连续失败熔断）、有界并发保护（共享额度、过载 503 快速拒绝）、业务指标（认证失败、限流、并发、授权拒绝、幂等）、管理员用户创建、授权管理接口、权限拒绝审计、幂等 Inbox（唯一约束占位与响应重放）、安全事件通道（认证失败与限流拒绝）、文件中心最小骨架（本地磁盘流式上传/下载、上传幂等与下载审计）与 OpenAPI 契约（路由/认证/幂等/错误码静态一致）、首个管理员离线引导已在本机通过 gofmt、编译、`go vet`、`go test`、`go test -race` 与 Node 静态门禁（go-zero 原生访问日志/panic 恢复/超时/降载默认开启并已由回归测试锁定）；读取类操作按规范不纳入逐条审计（文件下载按其数据归属单独纳入）；2026-11-29 已实现事件中心与 Webhook Inbox（事务内 Outbox、Inbox 唯一去重、HMAC 签名回调、事件列表与重试、任务变更事件），并完成真实进程端到端验证；用户表、审计表、Casbin 策略表、幂等表、安全事件表、文件表、任务表与事件/回调表迁移未在 PostgreSQL 16 执行，Redis 限流脚本与熔断未在目标 Redis 验证，并发上限、熔断阈值与业务指标未做真实压测或抓取；2026-11-28 已在本机隔离的临时 PostgreSQL 15.17 上执行全部迁移并完成真实依赖集成测试，Redis 限流脚本在临时 Redis 7.4.11 上验证通过，真实 API 进程端到端验证通过，但目标 PostgreSQL 16、PgBouncer 与 Redis 7.4.12 仍未验证，真实 Ubuntu 验证未执行，完整 G3 仍未完成，骨架标记为「未验证可部署」。

补充验证（2026-11-30）：本机 PostgreSQL 15.17 / Redis 7.4.11 上已验证 API 强制终止后 `pending` Outbox 重启恢复、同事件重放通知不重复，以及真实依赖上的上下文取消优雅关闭；`App.shutdown` 现等待全部后台协程退出后才关闭 Redis/数据库。最新 0012 数据库已完成 `pg_dump -Fc`、归档目录检查、空库恢复及逐表行数、45 个索引、62 个约束、12 条迁移版本与校验和比对。以上不改变完整 G3 受阻与「未验证可部署」状态，systemd SIGTERM、目标版本和异机 RPO/RTO 仍未验证。

补充验证（2026-12-01，WSL 目标版本）：在 WSL2 Ubuntu 24.04 + PostgreSQL 16.16 + PgBouncer(transaction) + Redis 7.4.12 + Nginx 1.30.8 + 生产 systemd 单元上，完成 12 个迁移、离线引导管理员（15 项授权）、直连与经 Nginx 的 `healthz/readyz/metrics` 200、登录 200、任务创建 201、幂等重放 201 且 `tasks=1`、`task.created` 事件 `delivered`（`attempts=1`）、通知按事件各 1 条且无重复；`systemctl restart` 观测到 Worker 停止→资源按序关闭→新进程启动；PostgreSQL 16.16 备份恢复源库与恢复库一致（15 表、45 索引、62 约束/40 CHECK、12 迁移，关键表行数一致）；Redis 停止时 `readyz` 200/redis degraded 且登录 200，PostgreSQL 停止时 `readyz` 503 且登录 500，恢复后均回到 200。WSL2 不等同真实独立服务器，跨机、压测、网络/磁盘故障与 RPO/RTO 仍未验证，状态仍为「未验证可部署」。

补充验证（2026-12-01 续三）：网络分区注入（iptables 按 API 进程 uid 定向丢包）下 Redis 丢包 `readyz` 200/redis degraded、登录 200，PgBouncer 丢包 `readyz` 503、登录受控 500，撤销规则后恢复 200；64MiB tmpfs 磁盘写满注入返回受控 500 `internal_error`，无 panic、无 staging 与临时文件残留，主实例不受影响；同机备份恢复 RTO 为 dump 1506ms + restore 2745ms（合计 4251ms），12 张业务表行数一致；持续压测饱和场景 503 全部来自 go-zero 自适应降载（CPU 981），受控速率稳态 1291 请求全部 200（p99 37ms）。以上均为 WSL2 单机结果，真实独立服务器、跨机部署与异机 RPO/RTO 仍未验证，状态仍为「未验证可部署」。

## 阶段 5：文件和上传下达中心（最小骨架）

原定在 G4 通过后实施。2026-11-27 在 G3 仍受阻期间按同一豁免原则提前实施最小骨架，延续 [ADR-0002](../decisions/ADR-0002-phase4-before-g3.md) 的边界：骨架代码只能标记为「未验证可部署」。

最小闭环包括本地磁盘对象存储（`internal/storage`）、文件元数据（`internal/filemeta`）、流式上传（内容哈希 + 上传幂等复用 Inbox Store）、租户隔离下载（下载审计）、同上传者秒传查询、分页列表、逻辑删除、撤销删除、保留期物理清理（`internal/fileretention`）、分片上传/断点续传（`internal/upload`）、任务中心（`internal/task`，任务下达、回执提交、验收/驳回/取消）、事件中心/Webhook Inbox（`internal/event`、`internal/webhook`，事务内 Outbox、Inbox 去重、HMAC 签名回调与事件重试）、Outbox 投递 Worker（`internal/event.Worker`，领取/分发/退避/死信/指标）与通知中心（`internal/notify`，任务通知幂等落库、列表与标记已读），并同步数据库迁移（`0006_files.sql`、`0007_files_soft_delete.sql`、`0008_files_deleted_at.sql`、`0009_upload_sessions.sql`、`0010_tasks.sql`、`0011_event_outbox_webhook_inbox.sql`、`0012_notifications.sql`）、OpenAPI 契约、静态门禁与文档。

至少执行：

```powershell
gofmt -w <本次Go文件>
go vet ./...
go test -race ./...
go build ./...
```

当前状态：2026-11-27 本地骨架完成并通过 gofmt、编译、`go vet`、`go test`、`go test -race` 与 Node 静态门禁（OpenAPI 契约已覆盖文件与分片上传接口，幂等要求收紧到写方法）；上传为流式处理且对象键由服务端生成，下载按租户隔离、支持 Range 断点续传（200/206 成功写审计，416 不写）；秒传限同租户同上传者，列表按租户键集游标分页并支持大小写不敏感的文件名子串过滤，逻辑删除记录 `deleted_at` 且可撤销恢复（恢复前校验对象仍在，缺失返回 409），并由后台协程在保留期到期后物理清理（先删对象再删元数据，写 `file.purge` 审计），启动即清理并每小时清理 staging 残留，每 6 小时对账磁盘孤儿对象（宽限期 24 小时，缺失对象只告警）；分片上传与断点续传已按 [ADR-0003](../decisions/ADR-0003-chunked-upload.md) 实现（`upload_sessions`/`upload_parts`、5 个端点、`uploading→merging→completed/canceled/expired` 状态机、分片功能键与处理器内幂等、流式合并、过期清理）；事件中心与 Webhook Inbox 已实现事务内 Outbox、`FOR UPDATE SKIP LOCKED` 领取、Inbox 唯一去重、HMAC 签名回调（时间窗与事件版本校验）、事件列表/重试与任务变更事件。多文件、版本管理、有效期、撤回/审核、归档、配额、带宽限制与调度中心仍未实现（Outbox 投递 Worker 与通知中心已实现并通过本机进程级端到端验证；通知无推送通道、无批量已读、保留期固定 90 天不可配，同机双 Worker 实例与同机跨进程双 API 已验证不重复通知，跨机多实例与 PgBouncer 事务池未验证；本机已完成 Redis/PostgreSQL 停止与恢复故障注入，目标环境故障注入未执行）；迁移（含 `0012_notifications.sql`）未在 PostgreSQL 16 执行；2026-11-28 已在本机临时 PostgreSQL 15.17 上完成迁移执行、文件元数据/上传会话/任务/事件/Webhook 真实集成测试与 2 MiB 分片上传合并端到端验证，但真实磁盘大文件、分片并发合并、目标 PostgreSQL 16/PgBouncer 与完整 G3 仍未验证，骨架标记为「未验证可部署」。

## 发布与上线

G1～G4 不是生产上线证明。上线仍须满足总规范 D.18，包括依赖漏洞、真实压测、迁移恢复、异机备份恢复、RPO/RTO、安全审计和文档一致性。任一安全或数据正确性门禁失败，状态只能为进行中、待验证或受阻。
