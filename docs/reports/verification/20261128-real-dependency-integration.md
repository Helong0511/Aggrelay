# 阶段 4/5 真实依赖集成与端到端验证报告（2026-11-28，2026-11-30 补充生命周期与恢复验证）

任务：在 G3 仍受阻期间，用本机隔离实例补做真实 PostgreSQL 与 Redis 验证，确认迁移、租户隔离、文件中心、任务中心、事件中心/Webhook Inbox 与限流脚本在真实依赖上可运行。
范围依据：[ADR-0002](../../decisions/ADR-0002-phase4-before-g3.md)、[阶段门禁](../../standards/phase-gates.md)、[Go 服务骨架](../../components/backend/go.md)。

## 结论

在本机临时 PostgreSQL 15.17 集群与临时 Redis 7.4.11 实例上完成：

- 按序执行 `deploy/migrations/0001` 至 `0012` 全部成功；最新全新库含 14 张业务表与 `schema_migrations` 共 15 张表、45 个索引与 62 个 `public` schema `pg_constraint` 约束（其中 40 个 CHECK）。
- 新增环境变量门控的真实依赖集成测试，覆盖用户存储、审计与安全事件、Casbin 策略持久化、文件元数据、上传会话、任务与回执存储、事件 Outbox/Inbox、Webhook 入站、幂等 Inbox 与 Redis 限流脚本，默认 `go test` 不依赖外部服务。
- 启动真实 API 进程，连接上述 PostgreSQL 与 Redis，完成健康检查、就绪检查、指标、登录、单次上传幂等重放与冲突、列表、秒传、Range 下载、逻辑删除，以及 2 MiB 分片上传合并与下载的端到端验证。
- 验证中发现并修复引导命令未授予文件中心权限的问题：修复前引导出的管理员访问 `/api/v1/files` 固定返回 403。
- 早期迁移在独立库上连续执行两遍均成功；2026-11-30 已对含任务、Outbox 与通知数据的最新 0012 数据库重跑 `pg_dump -Fc`、`pg_restore --list` 与空库恢复，逐表行数、表/索引/约束定义摘要、迁移版本及校验和全部一致。
- 2026-11-29 补充执行 `0010_tasks.sql`，任务中心 7 个端点接入真实数据库测试；任务列表、详情、回执与状态迁移均通过。
- 2026-11-29 补充执行 `0011_event_outbox_webhook_inbox.sql`，事件 Outbox 生命周期、Inbox 去重、Webhook 入站去重与任务事务内 Outbox 集成测试通过；真实进程端到端验证覆盖任务创建/回执/验收事件、回调首次/重复/坏签名/坏版本、事件列表与失败重试，全部通过。
- 依赖漏洞扫描发现 7 个可达漏洞，升级 OpenTelemetry 等模块后复扫为 0 个可达漏洞。

**2026-12-01 已在 WSL2 Ubuntu 24.04 LTS 上完成目标版本验证：PostgreSQL 16.16、PgBouncer（transaction 池）、Redis 7.4.12、Nginx 1.30.8、Go 1.27.4 与生产 systemd 单元，覆盖部署、迁移、健康检查、端到端、systemd 优雅关闭重启、PostgreSQL 16 备份恢复与 Redis/PostgreSQL 故障注入（详见下文「WSL Ubuntu 24.04 目标版本环境验证」）。但 WSL2 不等于真实独立服务器，仍未做跨机 Worker、目标机网络/磁盘故障、生产数据量压测、跨机恢复与 RPO/RTO 演练。因此阶段 4/5 仍标记为「未验证可部署」，不具备上线条件。**

## 环境

- 操作系统：Windows 11 10.0.26300。
- Go 1.27.4（`go.mod` 锁定）；Node.js 24.14.0。
- PostgreSQL：临时集群 `initdb -U aggrelay --auth=trust -E UTF8`，数据目录 `E:\Aggrelay\.tmp\pgdata`，监听 `127.0.0.1:55432`，未复用本机既有 PostgreSQL 15 服务的账号与数据。
- Redis：从社区 Windows 构建 `Redis-7.4.11-Windows-x64-cygwin` 解压后以 `--port 6380 --bind 127.0.0.1 --save "" --appendonly no` 启动；未连接、未修改本机既有 Redis 3.0.504 服务。
- 本机既有 Redis 3.0.504 不支持脚本内 `TIME` 后再写命令，无法执行生产用令牌桶脚本，因此不作为验证对象。

## 迁移执行

```powershell
psql -h 127.0.0.1 -p 55432 -U aggrelay -d aggrelay_test -v ON_ERROR_STOP=1 -f deploy/migrations/0001_users.sql
# 依次执行 0002 至 0010
```

结果：10 个迁移全部返回成功，无错误；`\dt` 显示 `users`、`audit_logs`、`casbin_rule`、`idempotency_keys`、`security_events`、`files`、`upload_sessions`、`upload_parts`、`tasks`、`task_receipts` 共 10 张表；`pg_indexes` 显示 27 个索引，包含 `(created_at, id)` 相关查询所依赖的 `files_tenant_created_idx`、`tasks_tenant_created_idx` 与上传会话索引。

## 迁移可重复执行与备份恢复演练

在独立数据库 `aggrelay_verify` 上按序执行两遍 `0001`～`0009`：

```powershell
foreach ($f in Get-ChildItem deploy/migrations/*.sql | Sort-Object Name) {
  psql -h 127.0.0.1 -p <临时端口> -U aggrelay -d aggrelay_verify -v ON_ERROR_STOP=1 -q -f $f.FullName
}
```

结果：两遍 9 个文件退出码均为 0。迁移全部使用 `CREATE TABLE/INDEX IF NOT EXISTS`、`ADD COLUMN IF NOT EXISTS` 与约束存在性判断，可重复执行；当前没有独立的迁移版本记录表，重复执行依赖 DDL 自身幂等。

备份恢复演练（同一实例同一版本，非异机、非目标 PostgreSQL 16）：

```powershell
pg_dump   -h 127.0.0.1 -p <临时端口> -U aggrelay -Fc -f .tmp/aggrelay_verify.dump aggrelay_verify
createdb / psql CREATE DATABASE aggrelay_restore
pg_restore -h 127.0.0.1 -p <临时端口> -U aggrelay -d aggrelay_restore --exit-on-error .tmp/aggrelay_verify.dump
```

结果：`pg_dump` 与 `pg_restore --exit-on-error` 退出码均为 0；恢复库 8 张表、21 个索引、30 个约束与原库一致；种子数据 `users`、`audit_logs`、`security_events`、`casbin_rule` 各 1 条在恢复后计数不变。该演练只证明同版本逻辑备份可完整恢复，不证明目标机异机恢复、RPO/RTO 或 PostgreSQL 16 行为。0010 执行后当前 schema 为 10 张表、27 个索引、39 个约束，但未重跑备份恢复演练。

> 说明：本轮重启临时集群时，原端口 `127.0.0.1:55432` 在本机绑定返回 `Permission denied`，改用同一集群的 `127.0.0.1:55440` 完成迁移与恢复演练；数据库版本、配置与数据目录未变。

## 依赖漏洞扫描与升级

使用 Go 官方漏洞扫描工具执行：

```powershell
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

首次扫描结果：7 个可达漏洞，全部来自 `go.opentelemetry.io/otel` 系列模块 `v1.40.0`（GO-2026-6975、GO-2026-6974、GO-2026-6505、GO-2026-5506、GO-2026-4985 等），另有 1 个模块级漏洞 `GO-2026-6865`（`github.com/klauspost/compress v1.20.1`）未被代码调用。

处置：将 OpenTelemetry 系列升级至 `v1.47.0`、`go.opentelemetry.io/proto/otlp` 升至 `v1.11.0`、`google.golang.org/grpc` 升至 `v1.83.2`、`github.com/klauspost/compress` 升至 `v1.20.2`，随后重新执行扫描：

```text
No vulnerabilities found.
Your code is affected by 0 vulnerabilities.
This scan also found 0 vulnerabilities in packages you import and 0
vulnerabilities in modules you require, but your code doesn't appear to call these.
```

升级后 `go build ./...`、`go vet ./...`、`go test ./...`、`go test -race ./...` 与全部真实依赖集成测试均通过。扫描只覆盖 Go 模块漏洞，不含操作系统软件包、基础镜像与前端依赖，CI 托管执行仍未发生。

## 新增集成测试

门控变量：

- `AGGRELAY_TEST_DATABASE_URL`：未设置时数据库集成用例跳过。
- `AGGRELAY_TEST_REDIS_ADDR`：未设置时 Redis 集成用例跳过。

覆盖内容：

- `internal/user/integration_test.go`：真实写入与按租户查询、跨租户不可见、同租户同名唯一冲突映射为 `ErrConflict`、跨租户同名可复用、非法用户标识在触库前拒绝、软删除后不可见且同名可重建。
- `internal/audit/integration_test.go`：审计成功/失败事件真实写入并回读字段、匿名事件用户标识为空、非法动作/结果/租户在入库前拒绝且不产生记录；安全事件真实写入、租户与用户可空、未知事件类型拒绝、保留期清理只删除早于截止时间的记录。
- `internal/authz/integration_test.go`：角色绑定与权限授予增量写入 `casbin_rule`、判定放行、动作与租户隔离、重建授权器后从数据库重新加载仍放行、撤销角色后不再放行、撤销权限后策略行被删除。
- `internal/filemeta/integration_test.go`：真实插入与查询、跨租户查询返回不存在、对象键唯一冲突、创建时间倒序列表、`(created_at, id)` 键集游标、大小写不敏感文件名子串过滤、同租户同上传者摘要查询、逻辑删除后从列表与秒传中消失、恢复、重复恢复不存在、跨租户删除不存在。
- `internal/upload/integration_test.go`：会话创建与查询、跨租户与跨用户不可见、分片同片同摘要幂等与不同摘要返回既有值、分片列表租户隔离、按摘要删除、`uploading→merging→completed` 状态机、重复开始合并与重复完成冲突、已完成不可取消、过期会话列表与标记过期、过期会话拒绝合并；并用两个并发 `BeginMerge` 验证 `SELECT ... FOR UPDATE` 行锁使状态转换串行（恰好一成功一冲突）。
- `internal/idempotency/integration_test.go`：唯一约束占位、重复占位返回既有记录、跨租户同名键独立、完成快照重放、已完成记录不被释放、过期记录被新请求接管、批量清理过期记录。
- `internal/ratelimit/redis_integration_test.go`：两个限流器实例共享同一 Redis 令牌桶（第 4 次被拒绝）、不同客户端键独立、限流键带正数 TTL；连接不可达时真实降级为进程内限流并返回预期结果。
- `internal/task/integration_test.go`：任务创建与回读、跨租户不可见、负责人提交回执、创建人验收与驳回、`rejected` 后重新提交、取消、终态重复操作冲突、按 `(created_at, id)` 键集游标分页、`status` 过滤与跨租户列表隔离；两个并发提交仅一个成功，另一个返回 `ErrConflict` 且最终只有 1 条回执。

实测命令与结果：

```powershell
$env:AGGRELAY_TEST_DATABASE_URL='postgres://aggrelay@127.0.0.1:55440/aggrelay_test?sslmode=disable'
$env:AGGRELAY_TEST_REDIS_ADDR='127.0.0.1:6380'
go test ./internal/user ./internal/audit ./internal/authz ./internal/filemeta ./internal/upload ./internal/idempotency ./internal/ratelimit ./internal/task ./internal/bootstrap ./internal/app -run Integration -count=1
go test -race ./internal/user ./internal/audit ./internal/authz ./internal/filemeta ./internal/upload ./internal/idempotency ./internal/ratelimit ./internal/task ./internal/bootstrap ./internal/app -run Integration -count=1
```

结果：全部通过，含竞态检测。

## 进程级端到端验证

使用临时配置启动真实进程（数据库 55432、Redis 6380、监听 `127.0.0.1:18080`），先离线引导租户管理员，再执行：

| 步骤 | 观测结果 |
|---|---|
| `GET /healthz` | 200 |
| `GET /readyz` | 200，`postgres` 与 `redis` 均 `ok` |
| `GET /metrics` | 200，暴露 7 个 `aggrelay_*` 业务指标 |
| 未携带令牌访问 `/api/v1/files` | 401 |
| `POST /api/v1/auth/login` | 200，返回 Bearer 令牌，`expires_in=3600` |
| `POST /api/v1/files` | 201，返回文件标识与 SHA-256 |
| 相同幂等键与相同内容重放上传 | 201，返回同一文件标识 |
| 相同幂等键与不同内容重放上传 | 409 |
| `GET /api/v1/files?limit=10` | 200，包含已上传文件 |
| `GET /api/v1/files/by-hash/{sha256}` | 200，命中同一文件标识 |
| `GET /api/v1/files/{id}` 携带 `Range: bytes=0-4` | 206，返回前 5 字节 |
| `DELETE /api/v1/files/{id}` | 204，列表不再包含该文件 |
| `POST /api/v1/files/uploads` | 201，`chunk_size=1048576`、`chunk_count=2` |
| 两次 `PUT .../parts/{0,1}` | 均 204，会话 `uploaded_parts` 为 `0,1` |
| `POST .../complete` | 201，合并大小 2097152，SHA-256 与声明一致 |
| 下载合并后的文件 | 200，字节数 2097152 |
| `GET .../uploads/{id}` | 200，状态 `completed` |

删除后执行恢复返回 409 `file_object_missing`，与当前设计一致：逻辑删除会尽力清理磁盘对象，恢复仅在对象仍存在时可用。

## 事件中心与 Webhook 进程级端到端验证（2026-11-29）

在临时 PostgreSQL 15.17（端口 55440）、临时 Redis 7.4.11（端口 6380）与监听 `127.0.0.1:18080` 的真实进程上，为新租户离线引导管理员后执行：

| 步骤 | 观测结果 |
|---|---|
| 管理员登录 | 200，返回 Bearer 令牌 |
| `POST /api/v1/users` 创建执行人 | 201 |
| `POST /api/v1/authz/roles` 绑定管理员角色 | 204 |
| 执行人登录 | 200 |
| `POST /api/v1/tasks` 下达任务 | 201 |
| 相同幂等键与相同请求体重放 | 201，`Idempotency-Replayed: true` |
| 执行人 `POST /api/v1/tasks/{id}/receipts` | 201 |
| 管理员 `POST /api/v1/tasks/{id}/accept` | 200，详情状态 `accepted` |
| `GET /api/v1/events` | 200，包含 `task.created`、`task.receipt.submitted`、`task.accepted` |
| 回调首次接收 | 202，写入 `sys_webhook_inbox` 与 Outbox |
| 同一外部事件 ID 再次回调 | 200，重复回调不重复入站 |
| 篡改签名（合法十六进制长度） | 401 |
| 不支持的 `event_version=2` | 400 |
| 事件列表包含回调事件 | 是 |
| `pending` 事件调用重试 | 409 `event_not_retryable` |
| 数据库置为 `failed` 后重试 | 200，状态回到 `pending`，`attempts=0` |
| 另一租户使用相同外部事件 ID 回调 | 202，按租户独立去重 |

审计核对：`event.retry` 成功与失败、`webhook.receive`、`task.create`、`task.receipt.submit`、`task.accept` 均落库；回调入站表按 `(tenant_id, provider, external_event_id)` 保留记录。

实测命令：

```powershell
$env:AGGRELAY_TEST_DATABASE_URL='postgres://aggrelay@127.0.0.1:55440/aggrelay_test?sslmode=disable'
go test -race ./... -count=1
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs
```

结果：Go 23 个包全部通过（含竞态检测），Node 静态门禁 22 项全部通过。

## 发现并修复

- `internal/bootstrap/bootstrap.go`：内置最小权限集缺少文件中心权限，修复前引导出的管理员访问 `/api/v1/files` 全部 403。现补充 `/api/v1/files` 的 `GET`、`POST`、`PUT`、`DELETE` 四条权限，引导授权数由 5 变为 9；重复引导幂等。
- `internal/ratelimit/redis_limiter.go`：令牌桶脚本把多字段写入 `HSET` 改为两条单字段 `HSET`，避免旧 Redis 对脚本内多字段写参数的兼容差异；判定语义不变。

## Outbox 投递与通知中心进程级端到端验证（2026-11-29）

在临时 PostgreSQL 15.17（端口 55440，迁移 0001～0012 已应用：14 表、44 索引）、临时 Redis 7.4.11（端口 6380）与监听 `127.0.0.1:18080` 的真实进程（`EventWorker` 走默认配置）上执行 `.tmp/e2e_notify.ps1`，18 项检查全部通过，脚本输出 `E2E NOTIFY PASS`。关键链路与观测：

| 步骤 | 观测结果 |
|---|---|
| 管理员登录 / 执行人登录 | 200，返回 Bearer 令牌 |
| `POST /api/v1/tasks` 下达任务并指派执行人 | 201 |
| 执行人 `GET /api/v1/notifications` 轮询 | 200，收到 `task.created` 通知，`unread_count` 含该条 |
| 管理员 `GET /api/v1/notifications` | 200，作为创建人收到同一条 `task.created` 通知（负责人与创建人各写一条，按用户去重） |
| 执行人 `POST /api/v1/notifications/{id}/read` | 204；首次 `Idempotency-Replayed: false`，同幂等键重放为 `true` |
| 执行人再次查询未读数 | `unread_count` 减 1 |
| 执行人提交回执 + 管理员验收 | 201 / 200 |
| 管理员查询通知 | 200，依次出现 `task.receipt.submitted`、`task.accepted` 通知 |
| 标记不存在的通知 | 404，响应体 `code=notification_not_found` |
| 非法 UUID 标记已读 | 404 `notification_not_found` |
| `GET /metrics` | 含 `aggrelay_event_delivered_total` 且值大于 0 |

证据要点：`sys_event_outbox` 中任务事件状态由 `pending` 经 `delivering` 转为 `delivered`；`notifications` 表唯一约束 `(tenant_id, user_id, source_event_id)` 保证同一事件对同一用户只写一条，重复 `Process` 不新增通知；`notification.read` 审计落库；`aggrelay_event_delivered_total` 在首次成功投递后才出现在 `/metrics` 中。

实测命令：

```powershell
$env:AGGRELAY_TEST_DATABASE_URL='postgres://aggrelay@127.0.0.1:55440/aggrelay_test?sslmode=disable'
$env:AGGRELAY_TEST_REDIS_ADDR='127.0.0.1:6381'
go test -race ./... -count=1
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs
```

结果：Go 全部包通过（含 event/notify/api 集成测试与竞态检测），Node 静态门禁 22 项全部通过；通知 API 契约（`GET /api/v1/notifications`、`POST /api/v1/notifications/{id}/read`）与 app 注册路由、错误码双向校验一致。

目标 PostgreSQL 16/PgBouncer 与真实多实例并发仍未验证，本机 15.17 结果不能替代目标环境，仍标记为「未验证可部署」。

## 数据库迁移工具验证（2026-11-29）

新增 `cmd/aggrelay-migrate` 与 `internal/migrate`，在临时 PostgreSQL 15.17（端口 55440）上以全新数据库 `aggrelay_migrate_verify` 从零验证：

| 步骤 | 观测结果 |
|---|---|
| `-dry-run` | 输出待应用 12 个（`0001_users`～`0012_notifications`），未建表 |
| 首次真实执行 | `本次应用 12 个，跳过 0 个` |
| 重复执行 | `本次应用 0 个，跳过 12 个`（幂等） |
| `schema_migrations` 行数 | 12 |
| 表数量 | 14 张业务表 + `schema_migrations` = 15 |
| 修改已应用迁移内容 | 校验和不一致，返回错误并拒绝执行（集成测试覆盖） |
| dry-run（已应用后） | 待应用 0 个、跳过 12 个 |

`internal/migrate` 的 `TestRunnerApplyIdempotent` 在真实数据库上覆盖首次应用、重复跳过、业务表不重复写入、dry-run 只读与篡改检测。迁移脚本在事务内执行，版本记录在迁移成功后单独写入，因此迁移脚本必须保持可重复执行。

## 备份恢复演练（2026-11-30）

在临时 PostgreSQL 15.17（端口 55440）上对 `aggrelay_test` 执行逻辑备份并恢复到全新库 `aggrelay_restore_verify`：

| 步骤 | 观测结果 |
|---|---|
| `pg_dump -Fc` | 退出码 0，耗时 0.635s，产物 54,401 字节 |
| `pg_restore --no-owner --no-privileges` 到空库 | 退出码 0，耗时 0.633s |
| 表数量 | 源库与恢复库均为 15（14 张业务表 + `schema_migrations`） |
| 索引数量 | 均为 45 |
| 约束数量 | 均为 197（业务表 193 + 版本表 4） |
| 关键表行数 | `users=7`、`tasks=5`、`notifications=6`，两侧一致 |
| `schema_migrations` | 两侧均为 0 行（此前集成测试已清理版本记录） |

实测命令：

```powershell
pg_dump -Fc -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_test -f .tmp/aggrelay_backup_20261130.dump
createdb -h 127.0.0.1 -p 55440 -U aggrelay aggrelay_restore_verify
pg_restore -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_restore_verify --no-owner --no-privileges .tmp/aggrelay_backup_20261130.dump
```

该结果只证明小规模逻辑备份/恢复链路可用，不代表生产 RPO/RTO；未做 WAL 归档、跨机恢复、真实数据量与目标 PostgreSQL 16 验证。

## 定时备份脚本与恢复防护验证（2026-11-30）

新增 `scripts/linux/backup.sh` 与 `scripts/linux/restore.sh`，在本机通过 Git Bash + PostgreSQL 15.17（端口 55440）实测：

| 检查 | 结果 |
|---|---|
| `bash -n` 语法检查 | 两个脚本均通过 |
| 备份脚本执行 | 生成 54,401 字节 dump，`pg_restore --list` 校验通过，退出码 0 |
| 恢复到空库 | `aggrelay_restore_verify` 恢复后 15 张表 |
| 非空库恢复 | 拒绝执行，输出「目标数据库不是空库（已有 15 张表）」，退出码 1 |
| 保留策略 | 预置 2020 年旧 dump，`AGGRELAY_BACKUP_RETENTION_DAYS=0` 执行后旧文件被删除，新备份保留 |

说明：PowerShell 直接捕获 Git Bash 标准输出时可能出现 `Bad file descriptor`，因此脚本验证输出重定向到日志文件；脚本自身在 Bash 内执行成功。目标 Linux 的 cron/systemd 定时触发、跨机恢复与 PostgreSQL 16 未验证。

## 依赖漏洞扫描与部署单元校正（2026-11-30）

- `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`：`No vulnerabilities found.`，退出码 0。
- 仓库根目录无 `package.json`/`package-lock.json`，Node 仅运行无第三方依赖的 `.mjs` 门禁脚本，`npm audit` 不适用。
- `deploy/systemd/aggrelay-go.service` 的 `ExecStart` 由不存在的 `aggrelay --config` 修正为实际入口 `aggrelay-api -config`。
- Ubuntu 验证清单补充 `aggrelay-go.service` 的 `systemd-analyze verify`、服务状态与 `/healthz`、`/readyz`、`/metrics` 检查。
- 上述均为本机静态/依赖验证，不代表 systemd 在 Ubuntu 已启动成功。

## 双 Worker 并发领取验证（2026-11-30）

`internal/event` 新增 `TestIntegrationConcurrentWorkersNoDuplicateNotifications`：同一真实 PostgreSQL 上启动 2 个 Worker 实例，写入 6 个 `task.created` 事件，等待全部 `delivered` 后逐事件检查通知数。

结果：`go test -race -count=3 -run TestIntegrationConcurrentWorkersNoDuplicateNotifications ./internal/event` 通过（7.842s）；每个事件均恰好生成 2 条通知（负责人 + 创建人），无重复投递。

该测试证明同机双实例下 `FOR UPDATE SKIP LOCKED` + 通知唯一约束可避免重复通知；测试本身未覆盖跨进程/跨机部署、PgBouncer 事务池、租约到期续期与 PostgreSQL 16。同机跨进程补证见下节。

## 同机跨进程双 API 投递验证（2026-11-30）

在本机 PostgreSQL 15.17（端口 55441）与 Redis 7.4.11（端口 6381）上启动两个独立 `aggrelay-api` 操作系统进程，分别监听 `127.0.0.1:18080` 与 `127.0.0.1:18081`，连接同一数据库；未经过 PgBouncer。两个进程的 `/readyz` 均返回 200，`postgres` 与 `redis` 检查均为 `ok`。

通过两个端口交替创建 12 个任务，所有请求均返回 201；随后逐任务核对 `sys_event_outbox` 与 `notifications`：12 个 `task.created` 事件全部转为 `delivered`，每个事件的 `source_event_id` 恰好对应 2 条通知（负责人与创建人各一条），无重复通知。验证脚本最终输出 `CROSS PROCESS PASS tasks=12`。

该结果只证明同机、跨操作系统进程、直连 PostgreSQL 时领取约束与消费者幂等有效；不覆盖跨机部署、PgBouncer transaction pooling、PostgreSQL 16、Redis 7.4.12、租约到期续期或高并发压测，完整 G3 与上线状态不变。

## Redis 与 PostgreSQL 故障注入恢复（2026-11-30）

在同一套本机 PostgreSQL 15.17、Redis 7.4.11 与真实 API 进程上，使用分步命令停止并恢复依赖，观测存活、就绪与登录行为。该验证不经过 PgBouncer，也不是目标版本或压测。

| 场景 | 观测结果 |
|---|---|
| 初始基线 | `/readyz` 200，PostgreSQL/Redis 均 `ok`；登录 200 |
| 停止 Redis | `/healthz` 200；`/readyz` 200，PostgreSQL `ok`、Redis `degraded`；登录 200，使用进程内限流降级 |
| 恢复 Redis | `/readyz` 200，Redis 回到 `ok`；登录 200；限流键 `aggrelay:ratelimit:login:v1:127.0.0.1` 存在且 TTL 为正值，确认重新写入 Redis |
| 停止 PostgreSQL | `/healthz` 200；`/readyz` 503，PostgreSQL `error`、整体 `unavailable`；登录 500 |
| 恢复 PostgreSQL | `/readyz` 200，PostgreSQL/Redis 均 `ok`；登录 200 |

Redis 故障期间的可选依赖降级、PostgreSQL 故障期间的必需依赖失败关闭以及恢复后的连接重连均符合当前设计。未验证进程崩溃、磁盘满、网络分区、PgBouncer 故障、目标版本与跨机故障场景；本机 PowerShell 包装脚本曾在 `pg_ctl` 管道处阻塞，后续改用分步命令完成，服务恢复日志与 HTTP 响应已单独核对。

## API 崩溃恢复、优雅关闭与 0012 恢复复核（2026-11-30）

在全新数据库 `aggrelay_lifecycle` 上执行 0001～0012，使用 PostgreSQL 15.17（端口 55442）、Redis 7.4.11（端口 6382）与真实 API 进程（端口 18082）完成以下验证。临时账号密码仅通过标准输入或进程环境传入，未写入报告。

| 场景 | 观测结果 |
|---|---|
| 延迟 Worker 并创建任务 | `POST /api/v1/tasks` 返回 201，任务与 Outbox 已提交 |
| 强制终止 API | 终止后 `task.created` 仍为 `pending`、`attempts=0`、通知数为 0，证明已提交事件未随进程退出丢失 |
| Worker 改为 100 ms 并重启 | 同一事件恢复为 `delivered`、`attempts=1`，创建人与执行人各收到 1 条通知 |
| 强制重放同一 Outbox 事件 | 再次 `delivered`，通知仍共 2 条、接收人 2 个，不存在重复 `(source_event_id,user_id)` |
| 真实依赖优雅关闭 | 临时 Go runner 调 `app.New`/`app.Run`，就绪 200 后取消上下文；2 ms 内返回 nil，输出资源顺序关闭日志，18082 已释放 |

关闭代码同步修复：`App` 用 `sync.WaitGroup` 统一管理 9 个后台协程，`shutdown` 在 HTTP 停止后取消并等待协程退出，再关闭 Redis 与数据库；等待受 `ShutdownTimeoutMs` 限制，超时聚合错误但仍继续关闭资源。单元测试覆盖正常顺序与超时路径，真实依赖 runner 只验证上下文取消，不替代 Ubuntu/systemd SIGTERM 时序。

随后停止 API，对含 1 个任务、1 条 Outbox、2 条通知、2 个用户及授权/审计数据的 0012 数据库执行恢复复核：

| 检查 | 结果 |
|---|---|
| `pg_dump -Fc` | 退出码 0，产物 39,241 字节 |
| `pg_restore --list` | 退出码 0，95 行目录，15 个 `TABLE DATA` 项 |
| `pg_restore --exit-on-error` 到空库 | 退出码 0 |
| 逐表行数 | 源库与恢复库 15 张表全部一致 |
| 表/索引/约束 | 15 张表、45 个索引、62 个 `public` schema `pg_constraint` 约束（40 个 CHECK）的数量与定义 MD5 摘要一致 |
| 迁移记录 | 12 条 `schema_migrations` 版本及 SHA-256 校验和摘要一致 |

这仍是同机、同版本、小规模逻辑恢复，不证明 PostgreSQL 16、PgBouncer、异机恢复或 RPO/RTO。

本轮最终门禁：`gofmt`、`git diff --check`、`go build ./...`、`go vet ./...`、`go test ./... -count=1`、`go test -race ./... -count=1` 全部通过；Node 静态门禁 22/22 通过。

## WSL Ubuntu 24.04 目标版本环境验证（2026-12-01）

本轮在 Windows 上通过 WSL2 建立一套贴近目标版本的 Linux 环境，首次在目标操作系统与目标软件大版本上部署并验证 Aggrelay。所有临时账号密码仅通过标准输入或环境文件（权限 600，root）传入，未写入本报告。

### 环境

- 操作系统：WSL2 Ubuntu 24.04 LTS（systemd 作为 PID 1，可用 `systemctl`）。
- PostgreSQL 16.16（PGDG 源），PgBouncer 以 `transaction` 池模式监听 `127.0.0.1:6432`，后端连 `127.0.0.1:5432`。
- Redis 7.4.12（锁定 `6:7.4.*`），启用密码认证。
- Nginx 1.30.8（nginx.org 源），反代 `127.0.0.1:18080`。
- Go 1.27.4，与 `go.mod` 一致，用于在 WSL 内构建 `aggrelay-api`、`aggrelay-migrate`、`aggrelay-bootstrap`。
- 使用仓库内生产 systemd 单元 `deploy/systemd/aggrelay-go.service` 部署，服务状态 `active (running)`。

### 部署与迁移

- `aggrelay-migrate` 应用 `0001`～`0012` 共 12 个迁移成功，`schema_migrations` 记录 12 条。
- 全新库含 15 张表、45 个索引、62 个 `public` 约束（40 个 CHECK）。
- 离线引导管理员成功，引导授权数为 15。

### 健康检查与端到端

| 检查 | 直连 `127.0.0.1:18080` | 经 Nginx `127.0.0.1:80` |
|---|---|---|
| `GET /healthz` | 200 | 200 |
| `GET /readyz` | 200，postgres 与 redis 均 `ok` | 200 |
| `GET /metrics` | 200 | 200 |

完成一次完整业务链路：管理员登录 200 返回 Bearer 令牌；`POST /api/v1/tasks` 创建任务 201；携带同一 `Idempotency-Key` 与相同请求体重放返回 201 且不产生新任务。

数据库核对：该任务 `tasks=1`；对应 `sys_event_outbox` 中 `task.created` 事件 `event_status=delivered`、`attempts=1`、`delivered_at` 非空；`notifications` 按事件各写 1 条，`source_event_id` 重复组为 0。

### systemd 优雅关闭

`systemctl restart aggrelay-go.service` 后，journal 先后出现“事件投递 Worker 已停止”“资源已按顺序关闭”与“HTTP 服务启动中”，服务重新 `active (running)`，HTTP 端口恢复 200。证明生产单元下的 SIGTERM 优雅关闭与重启时序生效。

### PostgreSQL 16 备份恢复（目标版本）

| 检查 | 结果 |
|---|---|
| `pg_dump -Fc` | 退出码 0，产物 38,819 字节 |
| `pg_restore --list` | 95 行目录，15 个 `TABLE DATA` 项 |
| `pg_restore --exit-on-error` 到空库 | 退出码 0 |
| 表 / 索引 | 源库与恢复库均为 15 张表、45 个索引 |
| 约束 / CHECK | 均为 62 个 `public` 约束、40 个 CHECK |
| 迁移记录 | 均为 12 条 |
| 关键表行数 | `users=1`、`tasks=1`、`sys_event_outbox=1`、`notifications=1`、`casbin_rule=16`，两侧一致 |

该演练首次在 PostgreSQL 16.16 上完成同机同版本逻辑备份恢复，源库与恢复库结构摘要与行数完全一致。

### 依赖故障注入（目标版本）

在生产 systemd 服务运行期间分步停止并恢复依赖：

| 场景 | 观测结果 |
|---|---|
| 基线 | `/healthz` 200、`/readyz` 200（postgres/redis 均 ok）、登录 200 |
| 停止 Redis | `/readyz` 200，redis `degraded`（`connection refused`），登录 200（进程内限流降级） |
| 恢复 Redis | `/readyz` 200，redis 回到 `ok` |
| 停止 PostgreSQL | `/readyz` 503，整体 `unavailable`，postgres `driver: bad connection`；登录 500 |
| 恢复 PostgreSQL | `/readyz` 200、`/healthz` 200、登录 200 |

故障恢复后再次执行完整端到端复测，行为与基线一致。

### 边界说明

WSL2 是运行在 Windows 上的 Linux 子系统，**不等于真实独立 Ubuntu 服务器**。本轮已验证目标操作系统与目标软件大版本（Ubuntu 24.04、PostgreSQL 16、PgBouncer、Redis 7.4.12、Nginx、systemd）上的部署、迁移、端到端、优雅关闭、备份恢复与依赖故障注入；下文「补充验证」进一步完成了 systemd 冷启动自启、PgBouncer 池指标、双实例并发领取与带载优雅关闭。但仍**未**覆盖：真实独立/跨机服务器部署、跨机 Worker、目标机网络分区与磁盘满、生产数据量压测、跨机恢复与 RPO/RTO 演练。因此项目仍标记为「未验证可部署」，上述结果不得用于宣称已通过完整 G3 或可上线。

### 补充验证（2026-12-01 续）

#### systemd 单元校验与冷启动自启

- 将 Redis 与 PgBouncer 由手动进程切换为 systemd 托管：安装仓库 `aggrelay-redis.service` 单元与三个资源覆盖 drop-in（nginx / pgbouncer / postgresql），清理 PgBouncer 残留 pidfile 与 unix socket 后由 systemd 启动；`postgresql@16-main.service` 持久化 `enable`。
- `systemd-analyze verify` 对 aggrelay-go / aggrelay-redis / pgbouncer / nginx 四个单元退出码 0。
- **发现并修复一个真实缺陷**：Ubuntu 24.04 自带 systemd 255.4 不接受 `MiB`/`MB` 后缀（仅接受 `M`，且 `M`=1024²），导致仓库单元中的 `MemoryHigh`/`MemoryMax` 被静默忽略，生效值为 `infinity`。已将 5 个 systemd 单元/覆盖文件的内存限值后缀由 `MiB` 改为 `M`，并同步更新 `tests/gates/config-templates.test.mjs` 的断言（`GOMEMLIMIT=1024MiB` 保持不变，Go 运行时接受该后缀）。修复后生效值：aggrelay-go `MemoryMax=1610612736`（1536 MiB）、`MemoryHigh=1342177280`（1280 MiB）；aggrelay-redis `MemoryMax=1073741824`（1024 MiB），`systemd-analyze verify` 无告警。
- 冷启动自启：执行 `wsl --shutdown` 后重新启动，`/etc/wsl.conf` 中 `systemd=true`，5 个服务（postgresql@16-main、pgbouncer、aggrelay-redis、aggrelay-go、nginx）全部 `active` 且 `enabled`，5 个端口（5432 / 6432 / 6379 / 18080 / 80）自动监听，`readyz=200`（postgres 与 redis 均 ok），经 Nginx 登录 200。

#### PgBouncer 池指标

经 Nginx → API → PgBouncer:6432 跑一笔真实事务（登录 + 创建任务）后，通过 admin 控制台（user=aggrelay）采集：

| 指标 | 值 |
|---|---|
| `pool_mode` | transaction |
| `max_prepared_statements` | 0 |
| `ignore_startup_parameters` | extra_float_digits |
| `admin_users` / `stats_users` | aggrelay / aggrelay |
| `SHOW DATABASES` aggrelay pool_size / min_pool_size | 10 / 2 |
| `SHOW POOLS` aggrelay cl_active | 7（事务池） |
| `SHOW STATS` aggrelay total_query_count / xact_count | 770 / 770 |

确认事务池模式、预编译语句关闭、真实事务统计正确反映在连接池上。

#### 双实例并发领取与去重

启动第二个 API 实例（端口 18081，与主实例共享 PgBouncer:6432 与 Redis:6379，两个 EventWorker 并发领取），交替经 Nginx（:80→18080）与 :18081 创建 12 个任务：12/12 返回 201；`sys_event_outbox` 13 条 `task.created` 全部 `delivered`（`attempts=1`）；通知按事件各 1 条，`dup_source_events=0`。证明目标版本（PostgreSQL 16.16 / PgBouncer transaction 池）下 `FOR UPDATE SKIP LOCKED` + 通知唯一约束可防重复。

#### 带载优雅关闭

并发 80 请求（`xargs -P8`）访问 `/api/v1/tasks` 期间执行 `systemctl stop` → `start`：80 请求全部 200，0 个 5xx、0 个连接拒绝；journal 关闭序列为「收到信号 → 事件投递 Worker 已停止 → 资源已按顺序关闭 → 已安全退出 → 新进程 HTTP 服务启动中」，`readyz` 恢复 200。

#### 进程硬崩溃（SIGKILL）与事件恢复

- 并发创建 20 个任务后立即 `systemctl kill -s SIGKILL`；systemd `Restart=on-failure` 于 7 秒后拉起，20 条任务全部持久化。
- **发现并修复一个真实缺陷**：原领取 SQL 只选 `event_status IN ('pending','failed')`，未回收 `delivering` 且租约已过期的行。崩溃时被领取的事件停在 `delivering` 且 `locked_until` 已设值，重启后永远不会再被领取（首测 `delivered=12/20`，8 条永久滞留）。已将 `internal/event/store.go` 的 `claimEventQuery` 改为同时回收 `event_status='delivering' AND locked_until <= now()` 的过期租约；新增集成测试 `TestIntegrationClaimReclaimsExpiredLease`，在 WSL PostgreSQL 16.16 上通过。
- 部署修复后的二进制并重启，Worker 自动回收此前 8 条滞留事件并各投递一次：`delivered=8/8`、`max_attempts=3`，通知按事件 1 条、`dup_source=0`；全库 `event_status='delivering' AND locked_until < now()` 计数为 0，`tenant_open_events=0`。

#### 读路径并发压测（WSL 目标版本）

- 2000 次 `GET /api/v1/tasks?limit=50`（`xargs -P20`）：服务稳定后 0 个非 200；延迟 p50≈38ms、p95≈135ms、p99≈234ms、max≈532ms、均值≈51ms。
- 说明：SIGKILL 重启后立即压测曾出现约 31% 的 503，属 go-zero 过载保护在启动期 CPU 抖动时的 fail-fast（带 `Retry-After`），进程稳定后复测为 0，非数据错误。该数值为 WSL2 资源受限环境结果，不代表生产容量上限。
- 注意：在共享验证库上运行事件集成测试会触发 `PurgeBefore` 的全局终态事件清理；验证环境应使用独立库，勿指向承载演示数据的库。

#### 网络分区注入（WSL 目标版本）

用 `iptables -I OUTPUT -m owner --uid-owner aggrelay -p tcp --dport <port> -j DROP` 对 API 进程定向注入丢包，删除规则即恢复：

- Redis 6379 丢包：`readyz` 仍 200 且 `redis` 为 degraded，登录 200（限流自动降级为进程内令牌桶），无 5xx 扩散。
- PgBouncer 6432 丢包：`readyz` 503（`unavailable`），登录 500 且返回受控 `internal_error`；journal 无 panic。
- 删除规则后两者均恢复 `readyz` 200、登录 200。

#### 磁盘写满注入（WSL 目标版本）

- 以 64MiB tmpfs 作为独立 `FileStorage.RootDir`，启动端口 18081 的临时 API 实例（共享 PgBouncer 与 Redis），上传 90MiB 文件（低于 100MiB 上限，但超过剩余空间）。
- 结果：返回 500 `internal_error`；journal 记录 `write .../staging/.upload-*: no space left on device`，`PANIC=0`。
- 上传后该目录下 `staging` 文件与 `.upload-*` 临时文件计数均为 0，defer 清理生效，无残留对象。
- 临时实例 `readyz` 仍 200；主实例 `readyz` 与登录均 200，未被波及。
- 说明：空间不足属服务端存储故障，按 500 受控返回；413 `file_size_too_large` 仍保留给请求体超过 `MaxUploadBytes` 的场景。

#### 同机备份恢复 RTO（WSL 目标版本）

- 在运行中数据库上执行 `pg_dump -Fc` 用时 1506ms，恢复到空库（`pg_restore --exit-on-error`）用时 2745ms，合计 4251ms，归档大小 52K。
- 恢复库与源库 12 张业务表行数逐一比对一致：users、audit_logs、casbin_rule、idempotency_keys、security_events、files、upload_sessions、tasks、sys_event_outbox、sys_event_inbox、sys_webhook_inbox、notifications。
- 限制：数据量为小体量，不代表生产数据量 RTO；跨机恢复仍未验证。

#### 持续压测（WSL 目标版本）

- 饱和压测（8 并发、无间隔、120s）：3820 请求，3295×200、525×503；journal 中 503 全部来自 go-zero 自适应降载（`dropreq, cpu: 981`），服务端处理耗时 0.3–25ms；判定为压测机 4 核被 curl/date 进程打满触发的预期保护，非数据错误。
- 受控速率稳态压测（4 并发、每请求间隔 200ms、90s）：1291 请求全部 200，CPU 占用 43%，延迟 p50=8ms、p95=24ms、p99=37ms、max=60ms；进程内存 16.9MiB。

### 本轮最终门禁

- `gofmt -l cmd internal`：无差异。
- `go build ./...`：退出码 0（Windows，首次冷构建 596s）。
- `go vet ./...`：退出码 0。
- `go test ./... -count=1`：23 个包全部通过。
- `go test -race ./... -count=1`：Windows 缺 C 编译器无法启用 cgo，改在 WSL Ubuntu 24.04（gcc 13.3 + Go 1.27.4 Linux）执行，23 个包全部通过，退出码 0。
- Node 静态门禁：22/22 通过。
- 2026-12-01 续：修正 systemd 单元 `MiB`→`M` 后缀并同步门禁断言后，复跑 `go build`/`go vet`/`go test` 与 Node 静态门禁 22 项，均通过。
- 2026-12-01 续二：修复事件租约回收缺陷后，`gofmt` 无差异、`go build`/`go vet`/`go test ./...` 全绿，`internal/event` 在 WSL Linux 下 `go test -race` 通过，Node 静态门禁 22/22 通过。
- 2026-12-01 续三：本轮无 Go 代码变更（仅验证脚本与文档）；磁盘写满、网络分区、同机 RTO 与持续压测完成后复跑 Node 静态门禁 22/22 通过。

## 文件变更

新增：

- `internal/user/integration_test.go`
- `internal/audit/integration_test.go`
- `internal/authz/integration_test.go`
- `internal/filemeta/integration_test.go`
- `internal/upload/integration_test.go`
- `internal/idempotency/integration_test.go`
- `internal/ratelimit/redis_integration_test.go`
- `internal/task/integration_test.go`
- `deploy/migrations/0010_tasks.sql`
- `deploy/migrations/0011_event_outbox_webhook_inbox.sql`
- `internal/task/store.go`、`internal/task/store_test.go`
- `internal/api/tasks.go`、`internal/api/tasks_test.go`
- `internal/event/event.go`、`internal/event/store.go`、`internal/event/cleanup.go`、`internal/event/event_test.go`、`internal/event/integration_test.go`
- `internal/webhook/webhook.go`、`internal/webhook/store.go`、`internal/webhook/webhook_test.go`
- `internal/api/events.go`、`internal/api/events_test.go`、`internal/api/webhooks.go`、`internal/api/webhooks_test.go`
- `deploy/migrations/0012_notifications.sql`
- `internal/notify/notify.go`、`internal/notify/store.go`、`internal/notify/consumer.go`、`internal/notify/notify_test.go`、`internal/notify/consumer_test.go`、`internal/notify/integration_test.go`
- `internal/event/worker.go`、`internal/event/worker_test.go`、`internal/event/worker_integration_test.go`
- `internal/api/notifications.go`、`internal/api/notifications_test.go`
- `cmd/aggrelay-migrate/main.go`、`internal/migrate/migrate.go`、`internal/migrate/migrate_test.go`
- `scripts/linux/backup.sh`、`scripts/linux/restore.sh`
- `.tmp/e2e_notify.ps1`（本机进程级通知端到端脚本，不纳入构建产物）
- `docs/reports/verification/20261128-real-dependency-integration.md`（本报告）

修改：

- `internal/bootstrap/bootstrap.go`：补齐文件中心权限。
- `internal/ratelimit/redis_limiter.go`：令牌桶脚本写入拆分。
- `go.mod`、`go.sum`：OpenTelemetry 系列升级至 `v1.47.0`，`proto/otlp`、`grpc` 与 `klauspost/compress` 同步升级以清除依赖漏洞。
- `.github/workflows/quality.yml`：新增 API 契约静态门禁与 Go 格式、编译、静态检查、竞态测试、依赖漏洞扫描作业。
- `tests/gates/docs.test.mjs`：必需文档清单登记本报告。
- `README.md`、`docs/standards/phase-gates.md`、`docs/components/backend/go.md`：同步本轮验证结论与未验证边界。
- `internal/app/app.go`、`internal/bootstrap/bootstrap.go`、`internal/audit/recorder.go`：注册任务中心 7 条路由、事件/Webhook 3 条路由，补充 `/api/v1/tasks` 与 `/api/v1/events` 的引导权限以及任务、事件、回调审计动作。
- `internal/config/config.go`：新增可选 `Webhook` 配置段（密钥环境变量与时间窗）。
- `internal/task/store.go`：任务创建与状态迁移在同一事务追加 Outbox 事件。
- `docs/api/openapi.json`：版本升至 0.13.0，新增任务中心 7 个操作、事件与回调 3 个操作及 Schema。
- `tests/gates/openapi.test.mjs`：新增公开回调路由、签名头断言与幂等排除。
- `configs/aggrelay-api.yaml.example`：新增 `Webhook` 配置段与密钥说明。
- `internal/app/app.go`：装配 `event.Worker` 与 `notify` 清理协程，注册通知列表与标记已读两条路由。
- `internal/bootstrap/bootstrap.go`：引导权限新增 `/api/v1/notifications` 的 `GET`、`POST`，授权数由 13 升至 15。
- `internal/config/config.go`：新增可选 `EventWorker` 配置段（轮询间隔、批量、租约、重试上限与退避），零值自动填充默认值。
- `internal/task/store.go`：任务创建与状态迁移在同一事务追加 Outbox 事件（已含本轮通知消费链路验证）。
- `internal/audit/recorder.go`：补充 `notification.read` 审计动作与 `notification` 资源类型。
- `docs/api/openapi.json`：版本升至 `0.14.0`，新增通知 2 个操作、参数与 Schema，错误码与 Go 源码双向校验一致。
- `tests/gates/openapi.test.mjs`：通知写接口纳入幂等键断言，`notification_not_found` 纳入错误码真实使用校验。
- `README.md`、`docs/standards/phase-gates.md`、`docs/components/backend/go.md`、`tests/README.md`：同步本轮 Outbox Worker、通知中心与端到端验证结论及未验证边界。
- `Makefile`：新增 `migrate` 目标。
- `deploy/systemd/aggrelay-go.service`：修正 API 二进制名与启动参数。
- `docs/deployment/native-config-templates.md`：新增数据库迁移、备份恢复与 RPO/RTO 章节。
- `internal/app/app.go`、`internal/app/app_test.go`：9 个后台协程统一纳入关闭等待，覆盖正常退出与超时仍释放资源，并完成真实依赖上下文取消验证。
- `scripts/wsl-deploy.ps1`：移除硬编码的数据库、Redis、JWT 与管理员口令，改为启动前从环境变量注入（要求不少于 16 字符）；systemd 单元改用 `EnvironmentFile=/etc/aggrelay/aggrelay.env`（0600 root），不再把秘密写入单元文件；同时删除仓库根残留的 `dump.rdb`。

## 生产入口与秘密注入验证（2026-12-02）

- `deploy/systemd/aggrelay-go.service` 增加 `EnvironmentFile=/etc/aggrelay/aggrelay.env`，数据库、Redis、JWT 与 Webhook 秘密不再依赖额外 drop-in 或单元内明文。
- 新增 `deploy/nginx/aggrelay-tls.conf.template`：80 跳转 443、TLS 1.2/1.3、`client_max_body_size 100m`、转发 `127.0.0.1:18080`、上传读超时 300s、HSTS/nosniff/DENY/no-referrer、访问日志不记录查询串。
- 修正 `deploy/nginx/nginx.conf.template`：上游端口 3000→18080、上传上限 16m→100m、读超时 30s→300s，并 include `/etc/nginx/conf.d/*.conf`。
- `tests/gates/config-templates.test.mjs` 扩展断言，覆盖秘密注入、上游端口、上传上限、TLS 结构与安全响应头，6/6 通过。
- 生产目录统一为 `/data/Aggrelay`：`WorkingDirectory`、二进制、迁移工具、文件存储根目录与备份目录均在该路径下；配置、秘密与 TLS 证书仍保留在 `/etc/aggrelay`，日志保留在 `/var/log/aggrelay`。
- `scripts/linux/backup.sh` 默认备份目录改为 `/data/Aggrelay/backups`；`README.md` 补充生产目录约定与 `/data` 数据盘要求。
- WSL2 验证：生产权限副本 `systemd-analyze verify` 退出码 0，仅有 WSL 未安装 `/data/Aggrelay/bin/aggrelay-api` 的预期提示；以临时自签证书与独立 Nginx 实例加载模板，`nginx -t` 通过，`https://127.0.0.1:18443/healthz` 与 `/readyz` 均返回 200，等价 80 端口返回 301，HSTS 等安全头存在；临时证书、配置与进程已删除。
- 生产布局冒烟：按仓库 systemd 单元将二进制部署到 `/data/Aggrelay/bin`，以 `aggrelay` 用户启动临时实例，`WorkingDirectory=/data/Aggrelay` 与 `ReadWritePaths=/data/Aggrelay /var/log/aggrelay` 生效；18081 端口 `/healthz`、`/readyz` 均返回 200，`/data/Aggrelay/files` 写探针通过。随后停止临时实例、恢复原配置并删除临时目录，原有服务保持 active、18080 `/healthz` 仍为 200。
- 仍未在真实服务器、真实域名与受信任证书上验证公网链路、证书链与跨机访问。

## 未验证与限制

- 已在 WSL2 Ubuntu 24.04 LTS 上验证目标版本（PostgreSQL 16.16、PgBouncer transaction 池、Redis 7.4.12、Nginx 1.30.8、Go 1.27.4、生产 systemd 单元），但 WSL2 不是真实独立服务器，结果不能替代完整 G3。
- 迁移可重复执行、独立 `schema_migrations` 版本与校验和记录均已验证；已在 PostgreSQL 16.16 上完成同机同版本备份恢复，但未做跨机恢复与 RPO/RTO 演练。
- 依赖漏洞扫描仅覆盖 Go 模块，CI 托管执行、系统软件包与供应链许可证检查未执行。
- WSL 内 PostgreSQL 16 已通过 PgBouncer transaction 池完成健康检查、登录与任务端到端；仍未验证生产级真实并发上限、连接复用压测与 `exec` 模式高并发行为。
- WSL 内 Redis 为目标 7.4.12 并启用密码认证；仍未验证哨兵、主从、持久化与多机时钟。
- 已在 WSL 生产 systemd 单元上验证 `systemctl restart` 的 SIGTERM 优雅关闭、依赖故障注入、网络分区注入、磁盘写满注入、同机备份恢复 RTO 与持续压测；仍未在真实独立服务器做生产数据量压测、跨机备份恢复与异机 RPO/RTO 演练。
- 上传与普通接口共享 `MaxInFlight`，仍无独立上传并发与带宽隔离；配额、多文件、版本、审核等业务能力未实现。
- 任务中心已完成真实进程端到端调用，但未实现逾期扫描、转派、撤回、附件与批量操作；已有基础任务通知中心（事件投递 → 通知落库 → 标记已读），但无推送通道、无到期提醒任务、无批量已读，保留期固定 90 天不可配。
- `0010_tasks.sql`、`0011_event_outbox_webhook_inbox.sql` 与 `0012_notifications.sql` 已在 WSL PostgreSQL 16.16 上执行并通过端到端与备份恢复比对；状态机行锁、`FOR UPDATE SKIP LOCKED` 与分页在 PgBouncer transaction 池下的常规流程已验证，但高并发压力下的行为仍未测。
- 事件中心已有 Outbox 投递 Worker（领取、分发、退避、死信、指标）并经本机进程端到端验证，但尚未实现下游外部系统投递（HTTP 推送、消息队列）、调度中心、上游系统注册表、对账或补偿；同机双 Worker 实例、同机跨进程双 API 与 WSL PgBouncer 下已验证不重复通知，跨机多实例、租约续期与高并发领取行为未验证。
- Webhook 只有一把全局 HMAC 密钥、仅支持 `event_version=1`，未实现按租户/提供方密钥、密钥轮换与签名算法协商；nonce 只参与签名，不单独持久化去重。
- 事件与回调保留期固定 30 天、清理批量固定 500 条，未提供配置项；没有回调列表查询与管理界面。
- 引导权限变更在运行中不会推送给其他实例，多实例需重启或人工协调。

## 风险等级

中等：真实依赖路径已在本机打通，且在 WSL2 Ubuntu 24.04 上完成目标版本（PostgreSQL 16.16、PgBouncer、Redis 7.4.12、Nginx、systemd）的部署、迁移、端到端、优雅关闭、备份恢复、依赖故障、网络分区、磁盘写满、同机 RTO 与持续压测验证；关键 SQL、唯一约束、状态机行锁、限流脚本、事件恢复均得到真实执行验证。但 WSL2 不是真实独立服务器，仍缺少跨机部署、生产数据量压测与异机 RPO/RTO 演练，尚不满足上线条件。
