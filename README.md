# Aggrelay

Aggrelay 是面向 4 核 CPU、8GB 内存、100GB 磁盘单机的 Go Web 后台管理框架项目。当前以总规范为约束，按阶段建立可验证的工程基线。

> 当前状态：阶段 1/2 本地设计门禁通过，阶段 3 配置模板静态门禁通过；阶段 4 Go 骨架、认证、租户 RBAC（含策略数据库持久化）、登录闭环、登录审计、登录限流（Redis 共享 + 本地降级 + 连续失败熔断）、有界并发保护（过载 503 快速拒绝）、业务指标（认证失败/限流/并发/授权拒绝/幂等）、管理员用户创建、授权管理接口、权限拒绝审计、幂等 Inbox、安全事件通道（认证失败与限流拒绝）、API 契约（OpenAPI 3.1）与首个管理员离线引导已通过本机编译、测试与静态门禁；阶段 5 文件中心最小骨架（本地磁盘流式上传/下载、内容哈希、上传幂等、租户隔离下载（支持 Range 断点续传）与下载审计、秒传查询、键集游标分页与文件名过滤、逻辑删除、撤销删除、保留期物理清理、staging 残留清理与磁盘对账；分片上传与断点续传已按 ADR-0003 实现，含 `upload_sessions`/`upload_parts`、5 个端点、流式合并与过期清理）；任务中心最小闭环（任务下达、回执提交、验收/驳回/取消、键集游标分页与租户隔离）已实现；事件中心与 Webhook Inbox（事务内 Outbox、`FOR UPDATE SKIP LOCKED` 领取、Inbox 唯一去重、HMAC 签名回调、事件列表与重试、任务变更事件）已实现；Outbox 投递 Worker 与通知中心（后台领取分发、指数退避与死信、任务通知幂等落库、通知列表与标记已读）已实现，并通过本机进程级端到端验证（事件投递 → 通知 → 已读 → 指标自增），上述阶段 5 能力均通过本机编译、测试与静态门禁。但迁移（含文件表、上传会话表、任务表与事件/回调表）未在 PostgreSQL 16 执行，且完整 G3 未通过，标记为「未验证可部署」。2026-11-28 另在本机隔离的临时 PostgreSQL 15.17 与 Redis 7.4.11 上完成全部迁移执行、真实依赖集成测试与进程级端到端验证，但两者均非目标版本，不能替代 G3。2026-12-01 已在 WSL2 Ubuntu 24.04 LTS 上完成目标版本部署与验证（PostgreSQL 16.16、PgBouncer transaction 池、Redis 7.4.12、Nginx 1.30.8、Go 1.27.4、生产 systemd 单元），覆盖迁移、端到端、`systemctl restart` 优雅关闭、PostgreSQL 16 备份恢复与 Redis/PostgreSQL 故障注入；但 WSL2 不是真实独立服务器，仍缺跨机、压测、网络/磁盘故障与 RPO/RTO，仍不具备运行、部署或上线条件。

## 当前边界

- 首个生产验证基线为 Ubuntu 24.04 LTS；Ubuntu 22.04.5 仅保留兼容目标。
- 全项目禁止使用 Docker、Docker Compose 或容器作为运行前提。
- 单机架构存在单点故障，不承诺自动高可用、零停机或无损容灾。
- 2026-11-28 已在本机隔离的临时 PostgreSQL 15.17 与 Redis 7.4.11 上完成全部迁移执行、真实依赖集成测试与进程级端到端验证；2026-11-30 补充同机跨进程投递、依赖停止恢复、API 强制终止后的 Outbox 恢复与通知重放去重、真实依赖优雅关闭，以及最新 0012 数据库备份恢复比对。2026-12-01 在 WSL2 Ubuntu 24.04 LTS 上完成目标版本（PostgreSQL 16.16、PgBouncer、Redis 7.4.12、Nginx、systemd）部署、迁移、端到端、优雅关闭、备份恢复与依赖故障注入验证；但 WSL2 非真实独立服务器，仍未完成跨机、性能压测与异机 RPO/RTO 验证结果。
- 生产部署根目录固定为 `/data/Aggrelay`：二进制、文件存储与备份位于该目录，配置、秘密与证书位于 `/etc/aggrelay`，日志位于 `/var/log/aggrelay`；`/data` 必须是已挂载的数据盘。

## 文档入口

- [文档索引](docs/README.md)
- [阶段 1：现状调查](docs/architecture/initial-assessment.md)
- [版本策略](docs/architecture/version-policy.md)
- [阶段 2：整机资源预算](docs/deployment/server-resource-budget.md)
- [数据库连接架构](docs/database/connection-architecture.md)
- [阶段门禁](docs/standards/phase-gates.md)
- [测试策略](docs/testing/test-strategy.md)
- [测试入口](tests/README.md)
- [阶段 4 Go 骨架说明](docs/components/backend/go.md)
- [阶段 4 骨架验证报告](docs/reports/verification/20261126-stage-4-skeleton.md)
- [阶段 5 文件骨架验证报告](docs/reports/verification/20261127-stage-5-files-skeleton.md)
- [真实依赖集成与端到端验证报告](docs/reports/verification/20261128-real-dependency-integration.md)
- [阶段 4 提前实施 ADR](docs/decisions/ADR-0002-phase4-before-g3.md)
- [本轮验证报告](docs/reports/verification/20261126-stage-1-3.md)
- [工程总规范](提示词/Cursor_Go_4核8G高并发后台框架_官方核验完整修订版_20261120.md)

## 当前可执行检查

安装 Node.js 24 后，在仓库根目录使用 PowerShell：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/check-env.ps1
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs
node --test tests/gates/config-templates.test.mjs
go build ./...
go vet ./...
go test -race ./...
```

这些命令只验证文档、预算、配置模板与 Go 骨架，不代表真实服务或生产环境验证通过。

数据库迁移使用 `cmd/aggrelay-migrate`，按文件名顺序幂等执行 `deploy/migrations/*.sql` 并记录到 `schema_migrations`：

```powershell
go run ./cmd/aggrelay-migrate -config configs/aggrelay-api.yaml -dry-run   # 只列待应用
go run ./cmd/aggrelay-migrate -config configs/aggrelay-api.yaml            # 真实执行
```

已应用的迁移文件不得修改，否则校验和不一致会拒绝执行。

## 后续实施顺序

阶段 1 现状调查 → 阶段 2 资源设计 → 阶段 3 原生基础设施验证 → 阶段 4 Go 核心框架。任一阶段未满足门禁，不进入下一阶段。

## 字符集

所有文本、脚本和配置统一使用 UTF-8。中文、特殊符号及跨平台行为必须按测试策略验证，禁止依赖系统默认字符集。
