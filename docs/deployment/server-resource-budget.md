# 4核8G、100GB 单机资源预算

更新时间：2026-11-26  
目标系统：Ubuntu 24.04 LTS，4 核 CPU，8192MiB 内存，100GB 规划磁盘  
状态：2026-11-26 本地 G2 设计门禁 5/5 通过；目标机实测未执行

机器可读唯一数据源：[resource-budget.json](../../configs/resource-budget.json)。配置模板必须引用相同数值，不得各自独立调大。

## 1. 内存预算

| 服务/场景 | MemoryHigh | MemoryMax | 初始说明 |
|---|---:|---:|---|
| PostgreSQL | 2048MiB | 2560MiB | 含 shared buffers、连接、查询和维护开销 |
| Redis | 768MiB | 1024MiB | maxmemory 之外保留碎片、客户端和运行时开销 |
| Go | 1280MiB | 1536MiB | GOMEMLIMIT 1024MiB，保留堆外内存 |
| PgBouncer | 128MiB | 192MiB | 连接代理、客户端和后台连接缓冲 |
| Nginx | 128MiB | 192MiB | 轻量反向代理，不承载未限制上传 |
| 轻量监控/日志 | 256MiB | 384MiB | 不默认部署重型可观测栈 |
| 备份/维护 | 384MiB | 512MiB | 有界压缩、校验和恢复任务 |
| **服务上限合计** | **4992MiB** | **6400MiB** | 包含备份与其他服务同时出现的场景 |
| **主机安全余量** | — | **1792MiB** | 内核、系统进程、页缓存、SSH 和应急操作 |

MemoryHigh 用于回收压力，MemoryMax 是 cgroup 最后保护，不是正常调度机制。上述数值不是 RSS 实测，也不证明所有内部分配存在硬上限；必须在目标机观察 `memory.current`、`memory.peak`、进程 RSS、Page Cache、Swap 和 OOM 事件。

### PostgreSQL 放大核算

初始参数：`shared_buffers=1GB`、`work_mem=2MB`、`maintenance_work_mem=128MB`、`max_connections=70`、并行 worker 全局 2、每个 gather 1。

规划压力场景按每个连接 4 个排序/哈希节点、2 个维护 worker 估算：

```text
shared_buffers                  1024MiB
work_mem: 70 × 2MiB × 4          560MiB
维护: 2 × 128MiB                  256MiB
连接、后台进程及其他规划开销        384MiB
规划合计                         2224MiB
MemoryMax 内规划余量               336MiB
```

该场景不是 PostgreSQL 内存硬上限。执行计划可能出现更多节点，实际开销也可能高于规划值；必须监控临时文件、慢查询、RSS 和 cgroup 压力，不能通过盲目增大 work_mem 优化单条 SQL。`effective_cache_size=4GB` 只影响规划器估算，不计入实际分配。

### Redis 与 Go

- Redis `maxmemory=512MB`，初始为可重建缓存，RDB/AOF 均关闭；任何持久化启用前须评估 fork 写时复制峰值。
- Redis `maxclients=128`、`maxmemory-clients=10%`，客户端输出缓冲另设硬/软限制，不能将 maxmemory 当成 RSS 上限。
- Go `GOMEMLIMIT=1024MiB` 是 runtime 软目标；服务 MemoryMax 1536MiB 是 cgroup 限制。还需观测 goroutine 栈、GC 元数据、序列化缓冲和原生内存。

## 2. CPU 与任务调度

| 服务/场景 | CPUWeight | IOWeight | 初始策略 |
|---|---:|---:|---|
| PostgreSQL | 200 | 200 | 全局并行 worker 2，每 gather 1，限制长查询 |
| Go | 200 | 100 | GOMAXPROCS 4；HTTP、DB、Redis 和后台分别限流 |
| Redis/PgBouncer/Nginx | 100 | 100 | 避免昂贵命令、无界等待和代理缓冲 |
| 监控/日志 | 50 | 50 | 低开销采集，合理频率 |
| 备份/维护 | 20 | 20 | 错峰、限速、可暂停 |

初始不设置硬 CPUQuota，以免关键服务在突发时被人为饥饿；是否增加配额由持续负载测试决定。GOMAXPROCS=4 是初始值，不代表始终使用四个核心。

### 有界并发起点

| 资源 | 初始上限 |
|---|---:|
| HTTP 在途请求 | 128 |
| 数据库总并发/Go MaxOpenConns | 40 |
| Redis 并发 | 64 |
| 文件上传/下载 | 4 / 8 |
| 事件投递/调度任务 | 4 / 2 |
| 普通任务队列/事件队列容量 | 256 / 512 |

所有队列必须满时背压或明确拒绝，任务必须有 Context、Deadline、最大重试和退出路径。文件、事件和定时任务不得共享无界资源池。

## 3. 连接与文件句柄

连接细节见 [数据库连接架构](../database/connection-architecture.md)。

- Go API 池 32 + Worker 池 8 = 40；PgBouncer 每 database 后端上限 50；PostgreSQL 总上限 70，至少预留 20 个非业务连接。
- PgBouncer `max_client_conn=800` 是客户端容量，不是 PostgreSQL 后端连接数。
- PgBouncer 规划 fd 峰值约为 800 客户端 + 50 后端 + 监听/日志/管理余量，初始 LimitNOFILE=4096。
- Redis 128 客户端加内部 fd，LimitNOFILE=2048；Go/PostgreSQL 为 4096；Nginx 每 worker 的句柄上限为 8192。
- 所有值必须通过 `/proc/<pid>/limits`、实际 fd 数、`SHOW POOLS` 和连接统计验证，不能只看配置文件。

## 4. 100GB 磁盘与 inode

以下为逻辑容量上限，GB 与内存 MiB 不混用；部署前须按实际文件系统可用容量重新校准。

| 用途 | 规划容量 | 控制方式 |
|---|---:|---|
| 系统与软件 | 15GB | apt 清理、版本盘点，禁止手工覆盖系统库 |
| PostgreSQL 数据 | 25GB | 表/索引增长监控、归档和生命周期 |
| PostgreSQL WAL/临时 | 10GB | WAL、临时文件和慢查询告警 |
| 上传、对象和分片 | 15GB | 用户/组织配额、临时目录上限、过期清理 |
| 本地备份 | 10GB | 限量保留、完整性校验；同盘不算容灾 |
| 日志与监控 | 5GB | 轮转、压缩、保留期和速率限制 |
| 未分配安全余量 | 20GB | 不作为日常可用容量 |
| **合计** | **100GB** | 任一分项不得侵占安全余量 |

初始动作阈值：总体或关键文件系统使用率达到 70% 告警，85% 暂停非关键上传、导出和本地备份，90% 进入关键业务保护并触发应急处置。inode 空闲低于 30%/15%/10% 时采用同等级动作。不得通过删除 PostgreSQL WAL、未知备份或未审计业务文件自救。

## 5. 场景预算

| 场景 | 必须保持的边界 | 验证状态 |
|---|---|---|
| 正常 | 在线 API 优先，后台低权重，连接和队列不超初始值 | 未执行 |
| 峰值 | 达到上限时背压，拒绝非关键任务，禁止重试风暴 | 未执行 |
| 缓存冷启动 | 限制回源并发，Redis 故障不直接打满数据库 | 未执行 |
| 备份并发 | 维护包含在 6400MiB 总上限内，CPU/IO 权重最低 | 未执行 |
| 恢复 | 限制恢复并发和磁盘写入，明确停机/RPO/RTO | 未执行 |
| 磁盘压力 | 提前暂停非关键写入，保留 PostgreSQL 安全空间 | 未执行 |
| 部署/重启 | 控制双进程瞬时内存，按顺序优雅停止和启动 | 未执行 |

## 6. 实测要求与剩余风险

在目标机记录整机及各服务 RSS、cgroup memory/CPU/IO、Go Heap、PostgreSQL 连接和临时文件、Redis 碎片与客户端缓冲、fd、网络连接、磁盘和 inode。正常、2 倍、3 倍及过载档位只作为测试强度，不预设 QPS。

当前没有异机备份位置、RPO/RTO 或真实 100GB 文件系统证据。本预算不能作为生产容量验收或高可用承诺。
