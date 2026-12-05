# 测试入口

当前包含阶段门禁测试，以及按环境变量门控的真实数据库/缓存集成测试；E2E、性能与恢复测试尚未纳入自动化命令。

## 环境

- Windows：Node.js 24、PowerShell 5.1。
- CI：Node.js 24。
- 不使用 npm 第三方依赖，不使用 Docker。

## 执行命令

在仓库根目录运行：

```powershell
# 只读采集本机环境，并生成新的脱敏盘点报告
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/check-env.ps1

# G1：文档与链接
node --test tests/gates/docs.test.mjs

# G2：资源预算
node --test tests/gates/resource-budget.test.mjs

# 阶段3静态模板
node --test tests/gates/config-templates.test.mjs

# 全部当前门禁
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs

# Go 单元与竞态测试（不需要外部服务，集成测试自动跳过）
go test ./...
go test -race ./...

# 真实依赖集成测试：未设置环境变量时对应测试自动 Skip
$env:AGGRELAY_TEST_DATABASE_URL = "postgres://aggrelay@127.0.0.1:55440/aggrelay_test?sslmode=disable"
$env:AGGRELAY_TEST_REDIS_ADDR = "127.0.0.1:6380"
go test -race ./internal/user ./internal/audit ./internal/authz ./internal/filemeta ./internal/upload ./internal/idempotency ./internal/ratelimit ./internal/task ./internal/event ./internal/notify ./internal/migrate ./internal/webhook ./internal/api ./internal/bootstrap ./internal/app
```

## 分类与数据隔离

- `tests/gates/`：无需外部服务的静态门禁，只读仓库文件。
- Go 包级 `_test.go` 保留在对应 package 旁；`integration_test.go` / `redis_integration_test.go` 通过 `AGGRELAY_TEST_DATABASE_URL`、`AGGRELAY_TEST_REDIS_ADDR` 门控，未设置即 Skip。
- 集成测试使用本机隔离的临时 PostgreSQL 集群与 Redis 实例，不连接生产，不使用 Docker。
- `internal/event` 与 `internal/webhook` 的集成用例覆盖 Outbox 追加/领取/投递/重试/死信、Inbox 去重、Webhook 入站去重、任务事务内 Outbox；迁移 `0011_event_outbox_webhook_inbox.sql`。
- `internal/event` 的 Worker 与 `internal/notify` 的集成用例覆盖任务事件投递 → 通知幂等落库（负责人与创建人各一条，重复 Process 不增）、持续失败转死信、同机双 Worker 并发领取不重复通知、列表键集游标与状态过滤、跨租户隔离、标记已读幂等与跨用户 404、未读数与过期清理；迁移 `0012_notifications.sql`。
- `internal/migrate` 的集成用例在真实 PostgreSQL 上验证首次应用、重复执行全部跳过、业务表不被重复写入、dry-run 只读，以及修改已应用迁移内容被校验和拦截；迁移版本记录在 `schema_migrations`。
- 2026-11-30 另用两个独立 API 进程连接同一 PostgreSQL 15.17，交替创建 12 个任务；全部事件投递成功且每个事件恰好生成 2 条通知。该结果不覆盖跨机、PgBouncer 或目标版本。
- 2026-11-30 已用真实 API 进程完成本机 Redis/PostgreSQL 停止与恢复故障注入：Redis 故障时就绪降级且登录可用，PostgreSQL 故障时就绪 503 且登录 500，恢复后均回到正常；未覆盖目标环境故障。
- 2026-11-30 已验证 API 强制终止后 `pending` Outbox 不丢失，重启后恢复投递；强制重放同一事件仍只产生 2 条通知。另通过临时 runner 在真实 PostgreSQL/Redis 上就绪后取消 `app.Run` 上下文，验证 9 个后台协程退出后才关闭连接并释放 HTTP 端口；该方式不替代 Ubuntu/systemd SIGTERM 验证。
- 2026-11-30 已对含任务、事件与通知数据的 0012 数据库执行 `pg_dump -Fc`、`pg_restore --list` 和空库恢复，15 张表逐表行数、45 个索引、62 个约束、12 条迁移版本与校验和比对一致；仍不替代目标 PostgreSQL 16、异机恢复或 RPO/RTO 演练。
- 2026-12-01 在 WSL2 Ubuntu 24.04 LTS 上以生产 systemd 单元部署，连接 PostgreSQL 16.16（经 PgBouncer transaction 池）与 Redis 7.4.12，完成迁移、登录/任务端到端、幂等重放、`systemctl restart` 优雅关闭、PostgreSQL 16 备份恢复与 Redis/PostgreSQL 故障注入；WSL2 非真实独立服务器，不覆盖跨机或生产压测。
- 后续性能、故障注入和恢复报告必须记录真实环境及原始结果。

## 当前未执行

已在 WSL2 Ubuntu 24.04 LTS 上执行目标版本（PostgreSQL 16.16 + PgBouncer transaction 池 + Redis 7.4.12 + Nginx + systemd）的部署、迁移、端到端、优雅关闭、备份恢复与依赖故障注入，但 WSL2 非真实独立服务器。以下仍未执行：真实独立/跨机 Ubuntu 服务器、生产数据量并发压测、网络分区、磁盘满、目标机进程崩溃注入、跨机 Worker、异机备份恢复与 RPO/RTO。本机 PostgreSQL 15.17 / Redis 7.4.11 结果与 WSL 结果均不代表完整 G3 或上线通过。
