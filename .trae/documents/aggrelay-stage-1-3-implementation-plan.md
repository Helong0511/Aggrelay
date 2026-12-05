# Aggrelay 阶段 1～2 完成及阶段 3 启动计划

## Context

仓库当前只有总规范文档，没有 Go 源码、测试、CI、数据库迁移或部署资产。用户要求依照规范先检查、完善，再开始实施。规范要求严格按阶段验证，禁止 Docker 和批量空壳代码，因此本轮先建立可信基线、资源预算和原生配置门禁，不直接生成整套后台框架。

已确认：

- 本机为 Windows，Go 1.26.0、Git 2.52.0、Node 24.14.0、npm 11.19.1；未找到 PostgreSQL、PgBouncer、Redis 命令。当前 Go 低于目标版本，但不妨碍本轮文档、预算和静态配置校验。
- 2026-11-26 官方复核确认 Go 1.27.4/1.26.11、PostgreSQL 16.16、PgBouncer 1.26.1、Redis 7.4.12、go-zero 1.10.3、GORM 1.31.1、JWT 5.3.0、Casbin 3.11.0 均有官方发布依据；版本存在不等于项目兼容性已通过。
- 规范中的 PgBouncer 1.26.1 链接错误：正确官方路径为 `https://www.pgbouncer.org/2026/10/pgbouncer-1-26-1`。该版本修复三个 CVE。
- Ubuntu 26.04 LTS 已发布，但用户选择 Ubuntu 24.04 LTS 作为首个生产验证基线；22.04.5 仅保留兼容说明。目标磁盘按 100GB 规划。
- 所有 Ubuntu、真实服务、性能、备份恢复结论必须标记为“未执行”，不能用 Windows 静态检查替代。

## 本轮范围与阶段边界

1. 完成阶段 1：真实现状、版本与环境基线。
2. 完成阶段 2：4核8G、100GB 磁盘的资源设计和自动化不变量检查。
3. 在 G1/G2 检查通过后，启动阶段 3：生成原生 PostgreSQL、PgBouncer、Redis、systemd、Nginx 配置模板并做静态校验。
4. 阶段 3 的真实 Ubuntu 验证未完成前，不创建 `go.mod`、`cmd/`、`internal/`、业务迁移或认证/RBAC 代码，不宣称进入阶段 4。

## 实施步骤

### 1. 修正规范并建立阶段 1 基线

- 更新 [总规范](file:///e:/Aggrelay/提示词/Cursor_Go_4核8G高并发后台框架_官方核验完整修订版_20261120.md)：仅修正已证实的 PgBouncer 链接，追加 2026-11-26 复核记录及 Ubuntu 26.04 已发布但本项目暂不自动切换的说明；不重写既有业务条款。
- 新建 [initial-assessment.md](file:///e:/Aggrelay/docs/architecture/initial-assessment.md)：记录空仓库、已有/缺失组件、依赖、测试、CI、部署、数据库现状，以及 P0～P2 差距和阶段状态。
- 新建 [version-policy.md](file:///e:/Aggrelay/docs/architecture/version-policy.md) 和脱敏的 [windows-20261126.md](file:///e:/Aggrelay/docs/reports/environment/windows-20261126.md)：区分本机版本、目标版本、官方核验结果和未验证兼容性，附官方来源与复核日期。
- 建立 [README.md](file:///e:/Aggrelay/README.md)、[docs/README.md](file:///e:/Aggrelay/docs/README.md)、[tests/README.md](file:///e:/Aggrelay/tests/README.md)、[phase-gates.md](file:///e:/Aggrelay/docs/standards/phase-gates.md) 和 [test-strategy.md](file:///e:/Aggrelay/docs/testing/test-strategy.md)。只链接真实存在的交付物，明确未实现功能。

### 2. 完成整机资源与连接预算

以 [resource-budget.json](file:///e:/Aggrelay/configs/resource-budget.json) 为机器可读数据源，生成 [server-resource-budget.md](file:///e:/Aggrelay/docs/deployment/server-resource-budget.md)、[connection-architecture.md](file:///e:/Aggrelay/docs/database/connection-architecture.md) 和 [ADR-0001-database-pool.md](file:///e:/Aggrelay/docs/decisions/ADR-0001-database-pool.md)。

初始 cgroup 预算如下，均为待实测校准的设计上限，不是实测占用：

| 服务/场景 | MemoryHigh | MemoryMax |
|---|---:|---:|
| PostgreSQL | 2048MiB | 2560MiB |
| Redis | 768MiB | 1024MiB |
| Go | 1280MiB | 1536MiB |
| PgBouncer | 128MiB | 192MiB |
| Nginx | 128MiB | 192MiB |
| 轻量监控/日志 | 256MiB | 384MiB |
| 备份/维护 | 384MiB | 512MiB |
| **合计** | **4992MiB** | **6400MiB** |

- 所有 MemoryMax 同时达到上限时仍为主机、内核、页缓存和应急操作保留 1792MiB。
- PostgreSQL 初始设计：`shared_buffers=1GB`、`work_mem=2MB`、`maintenance_work_mem=128MB`、`max_connections=70`；文档必须计算 `work_mem × 排序/哈希节点 × 并发会话` 的放大，不将估算当成硬保证。
- Redis 初始 `maxmemory=512MB`，MemoryMax 另留碎片、客户端缓冲和运行时开销；持久化策略待数据分类与 fork 峰值验证。
- Go 初始 `GOMEMLIMIT=1024MiB`，低于 MemoryMax，为堆外内存和峰值分配留余量。
- CPU 先采用权重与低优先级维护任务，不机械硬切四核；后台、备份、压缩均有界、可暂停。
- 连接预算：唯一 `database/sql` 连接池所有者，计划 API 32 + Worker 8，总计 40；GORM 后续必须复用同一 `*sql.DB` 且默认关闭 `PrepareStmt`。PgBouncer 初始 `pool_mode=transaction`、`default_pool_size=20`、`max_db_connections=50`、`reserve_pool_size=5`、`max_client_conn=800`；明确 default pool 按 user/database、max_db_connections 按 PgBouncer database 作用域。PostgreSQL 70 连接中至少保留 20 个给迁移、备份、监控和应急，实际组合由专项测试验证。
- 100GB 初始规划：系统/软件 15GB、PostgreSQL 数据 25GB、WAL/临时 10GB、上传及分片 15GB、本地备份 10GB、日志/监控 5GB、未分配安全余量 20GB。所有目录设置配额/告警和清理边界；同盘备份不算灾难恢复，异机副本及 RPO/RTO 仍待确认。
- 文件句柄按客户端 socket、后端 socket、日志和监听 fd 加安全余量核算；后台并发、队列、文件传输均给出初始上限并标记待压测。

### 3. 建立可执行门禁并开始阶段 3

- 新建 [check-env.ps1](file:///e:/Aggrelay/scripts/windows/check-env.ps1)，只采集版本、路径、服务和磁盘信息，输出脱敏报告，不自动安装或升级软件。
- 新建 [docs.test.mjs](file:///e:/Aggrelay/tests/gates/docs.test.mjs)、[resource-budget.test.mjs](file:///e:/Aggrelay/tests/gates/resource-budget.test.mjs) 和 [config-templates.test.mjs](file:///e:/Aggrelay/tests/gates/config-templates.test.mjs)，使用 Node 内置测试器，不引入额外依赖。覆盖 UTF-8、内部链接、真实状态标记、内存总和、连接上限、磁盘分配、必要配置键和秘密占位检查。
- 新建 [quality.yml](file:///e:/Aggrelay/.github/workflows/quality.yml)，串行执行文档、预算、配置门禁；禁止 `continue-on-error`，真实服务测试单独标记需要原生 Ubuntu 环境，不伪装通过。
- G1/G2 通过后创建 [deploy](file:///e:/Aggrelay/deploy) 下的 PostgreSQL、PgBouncer、Redis、systemd、Nginx 非敏感模板及配置说明。PgBouncer 使用已核实的 1.26.1 参数；Redis、PostgreSQL 和 systemd 参数与预算数据源一致。不写入真实密码、Token 或私钥，不执行本机服务安装。

## 验证

在 Windows 项目根目录实际执行并保存结果：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/windows/check-env.ps1
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs
node --test tests/gates/config-templates.test.mjs
```

另用 Node 检查所有交付文本为合法 UTF-8、无占位秘密、内部链接有效；最终报告只列真实执行且有效的命令及结果。

阶段 1/2 只有在文档、预算测试全部真实通过后才标记“设计完成”；资源实测仍为“未执行”。阶段 3 只标记“模板已生成、静态检查通过/失败（按实际结果）”。

后续在 Ubuntu 24.04 目标机执行 `systemd-analyze verify`、`nginx -t`、`pg_isready`、`redis-cli PING`、PgBouncer `SHOW POOLS/STATS/DATABASES/CONFIG`、transaction pooling 会话状态矩阵、服务重启、cgroup/FD/端口检查。未获得该环境前，这些项目保持“未执行/受阻”，G3 不放行，也不进入 Go 核心实现。

## 剩余风险与后续

- 当前没有 4核8G Ubuntu 24.04 实测环境，无法证明 RSS、CPU、IO、QPS、备份恢复或高负载安全性。
- 100GB 单盘容量和同盘备份不能提供异机容灾；RPO、RTO、异机备份位置与保留期待后续确认。
- 本机 Go 1.26.0 必须在阶段 4 前按官方方式升级或并行安装 Go 1.27.4，并重新盘点；本轮不修改工具链。
- 本轮不声称具备业务功能、生产可上线或合并验收资格，只交付可核验的阶段 1/2 基线和阶段 3 静态起点。
