# Go 服务骨架（阶段 5，文件中心与任务中心最小骨架）

更新时间：2026-12-01  
状态：骨架、认证核心、租户 RBAC、幂等 Inbox、安全事件通道、文件中心与任务中心最小骨架已通过本机编译、静态检查、单元测试与竞态检测；并已在本机隔离的临时 PostgreSQL 15.17 与 Redis 7.4.11 上完成迁移、真实依赖集成测试与进程级端到端验证；2026-12-01 另在 WSL2 Ubuntu 24.04 LTS 上用生产 systemd 单元完成目标版本（PostgreSQL 16.16 + PgBouncer transaction 池 + Redis 7.4.12 + Nginx 1.30.8）部署、迁移、登录/任务端到端、幂等重放、`systemctl restart` 优雅关闭、备份恢复与依赖故障注入。**WSL2 非真实独立服务器，逐功能集成测试仍主要在本机 15.17 上执行，跨机、压测、网络/磁盘故障与 RPO/RTO 未验证，仍标记为「未验证可部署」。**

## 范围

本轮实现进程骨架的基础设施层、认证核心、租户 RBAC、登录闭环、管理员用户创建、授权管理、幂等 Inbox、安全事件通道、文件中心最小骨架（本地磁盘流式上传/下载、分页列表、同上传者秒传查询、逻辑删除、分片上传与断点续传）与任务中心最小闭环（任务下达、回执提交、验收/驳回/取消），依据 [ADR-0002](../../decisions/ADR-0002-阶段4提前实施.md) 与 [ADR-0003](../../decisions/ADR-0003-分片上传与断点续传.md) 在完整 G3 通过前提前实施。事件与 Webhook Inbox 等模块尚未实现。

| 能力 | 状态 |
|---|---|
| 配置加载与校验（回环监听、预算上限） | 已实现并有单元测试 |
| 结构化日志 | 使用 go-zero logx，配置项透传 |
| 唯一 `database/sql` 连接池 | 已实现，参数来自 resource-budget.json |
| Redis 客户端（短超时、有界池、有限重试） | 已实现 |
| HTTP 服务与路由 | 基于 go-zero rest |
| 健康检查 `/healthz`、`/readyz` | 已实现 |
| 指标暴露 `/metrics` | 默认注册表 + 业务指标（认证失败、限流、并发、授权拒绝、幂等） |
| 请求 ID 与安全响应头中间件 | 已实现 |
| 访问日志与 panic 恢复 | 复用 go-zero 原生 Log/Recover 中间件（默认开启，配置回归测试锁定） |
| 优雅关闭顺序 | 已实现并有单元测试；真实 PostgreSQL/Redis 上下文取消验证通过，systemd SIGTERM 未验证 |
| Argon2id 密码哈希与 PHC 校验 | 已实现并有单元测试 |
| JWT 签发与严格校验 | 已实现并有单元测试 |
| Bearer 认证中间件 | 已实现并有单元测试 |
| 多租户 RBAC（Casbin v3.11.0，domain 隔离） | 已实现并有单元测试 |
| 权限中间件（401/403/500，拒绝写审计） | 已实现并有单元测试 |
| 登录路由 `/api/v1/auth/login` 与 `/api/v1/auth/me` | 已实现并有单元测试 |
| 用户存储（租户隔离 SQL）与迁移文件 | 已实现，本机 PostgreSQL 15.17 集成测试通过；目标 PostgreSQL 16 未验证 |
| 登录审计（与运行日志分离，失败不阻断登录） | 已实现并有单元测试 |
| 登录限流（Redis 共享令牌桶，故障降级进程内，连续失败熔断） | 已实现并有单元测试 |
| 有界并发保护（共享额度、过载立即 503 不排队） | 已实现并有单元测试 |
| 管理员创建用户（Bearer 认证 + `users:create` 权限） | 已实现并有单元测试 |
| Casbin 策略持久化（`casbin_rule` 表、启动加载、增量写库） | 已实现，本机 PostgreSQL 15.17 真实引导写入通过；目标 PostgreSQL 16 未验证 |
| 授权管理接口（角色绑定/解绑、权限授予/撤销，写审计） | 已实现并有单元测试 |
| 首个管理员离线引导命令（无内置默认账号密码） | 已实现，本机 PostgreSQL 15.17 真实引导与登录通过；目标 PostgreSQL 16 未验证 |
| 幂等 Inbox（`Idempotency-Key`、唯一约束、响应重放、过期清理） | 已实现，本机 PostgreSQL 15.17 唯一约束与租约占用集成测试通过；目标 PostgreSQL 16/PgBouncer 未验证 |
| 安全事件通道（认证失败、限流拒绝，租户可空，90 天清理） | 已实现，本机 PostgreSQL 15.17 真实写入与保留期清理集成测试通过；目标 PostgreSQL 16 未验证 |
| 文件上传下载（本地磁盘流式存储、内容哈希、上传幂等、下载 Range 断点续传、下载审计，最小骨架） | 已实现，本机真实进程端到端验证通过（上传/重放/列表/秒传/Range/删除）；目标 PostgreSQL 16 未验证 |
| 分片上传与断点续传（`upload_sessions`/`upload_parts`、5 个端点、流式合并、过期清理） | 已实现，本机真实进程 2 MiB 分片合并端到端验证通过；目标 PostgreSQL 16 未验证 |
| 任务中心（`tasks`/`task_receipts`、7 个端点、回执与状态机、键集游标分页） | 已实现，本机 PostgreSQL 15.17 集成测试通过；目标 PostgreSQL 16 未验证 |
| API 契约 `docs/api/openapi.json`（当前 33 个操作） | 已实现，路由/认证/幂等/错误码静态校验通过，未联调 |
| 分布式/多实例共享限流 | 已实现，本机 Redis 7.4.11 真实脚本、共享桶与降级验证通过；目标 Redis 7.4.12 未验证 |
| 真实数据库/缓存集成测试 | 已在本机 PostgreSQL 15.17 与 Redis 7.4.11 执行环境变量门控集成测试（用户、审计与安全事件、Casbin 持久化、文件元数据、上传会话、幂等、限流脚本）；目标环境未执行 |

## 目录

```text
cmd/aggrelay-api/main.go     进程入口、日志初始化、信号处理
cmd/aggrelay-bootstrap/main.go  离线首个管理员引导命令
cmd/aggrelay-migrate/main.go 数据库迁移命令（版本表 + 校验和，幂等）
internal/config/             配置结构、校验、DSN 与秘密解析
internal/db/                 唯一连接池
internal/migrate/            按文件名顺序执行迁移并记录 schema_migrations
internal/cache/              Redis 客户端
internal/httpx/              健康检查、并发保护与中间件
internal/auth/               密码哈希、JWT 签发校验、Bearer 认证中间件
internal/authz/              Casbin 多租户 RBAC、SQL 策略适配器与权限中间件
internal/bootstrap/          首个管理员引导逻辑（可测试）
internal/user/               租户隔离的用户查询与创建
internal/audit/              操作审计与安全事件记录（与运行日志分离）
internal/idempotency/        幂等 Inbox：唯一约束占位、响应重放与过期清理
internal/storage/            本地磁盘对象存储：键校验、流式写入、原子落盘
internal/filemeta/           文件元数据存取（租户隔离 SQL）
internal/upload/             分片上传会话存储与过期清理（租户隔离 SQL）
internal/task/               任务与回执存取、状态机与租户隔离（租户隔离 SQL）
internal/fileretention/      已删除文件保留期物理清理协程
internal/metrics/            业务指标注册与自增入口（Prometheus 默认注册表）
internal/ratelimit/          Redis 共享令牌桶、进程内降级限流与客户端地址提取
internal/api/                登录、当前身份、用户创建与授权管理等 HTTP 处理器
internal/app/                依赖组装与关闭顺序
deploy/migrations/           数据库迁移 SQL
configs/aggrelay-api.yaml.example  示例配置（不含秘密）
```

## 关键设计

- 连接池唯一所有者是 `database/sql`：API 32 个打开连接、16 个空闲连接，生命周期 1800 秒、空闲 300 秒，与预算一致。
- DSN 强制 `default_query_exec_mode=exec`，避免 pgx 命名 prepared statements 与 PgBouncer `transaction` 池冲突。
- 密码只从环境变量读取，配置文件中仅保存环境变量名，禁止提交真实秘密。
- HTTP 监听地址、数据库地址、Redis 地址均必须为回环地址，防止误暴露。
- `MaxConns`、`MaxBytes`、`Timeout` 分别对应并发上限、请求体上限和请求超时，超过预算直接拒绝启动。
- Redis 故障只使 `/readyz` 标记 `degraded`，不阻断就绪；PostgreSQL 故障返回 503。
- 关闭顺序固定为：HTTP 停止接收并等待在途请求 → 取消并等待全部后台协程退出 → 缓存 → 数据库，整体受 `ShutdownTimeoutMs` 约束；等待超时聚合错误但仍继续关闭缓存与数据库。
- 启动前先探测监听地址：端口被占用时返回可读错误而非让 go-zero `handleError` panic 退出；探测与正式启动之间仍有极小竞争窗口，窗口内被抢占仍会 panic。

## 认证核心

| 项 | 取值 |
|---|---|
| 密码哈希 | Argon2id，m=19456 KiB、t=2、p=1、盐 16 字节、输出 32 字节 |
| 哈希格式 | PHC `$argon2id$v=19$m=19456,t=2,p=1$salt$hash` |
| 解析外部哈希上限 | m≤65536、t≤10、p≤8、哈希长度 16～64，超限直接拒绝 |
| 密码长度上限 | 1024 字节 |
| JWT 算法 | HS256，显式 `WithValidMethods`，拒绝其他算法 |
| JWT 密钥 | 至少 32 字节，不足拒绝构造签发器 |
| JWT 校验 | issuer、audience、exp（必填）、nbf、iat 全部校验 |
| JWT 声明 | `tid`（租户）、`uid`（用户）必填，且 `sub == uid` |
| JWT TTL | 1 分钟～24 小时 |
| 认证失败响应 | 401、`WWW-Authenticate: Bearer`、`{"code":"unauthorized","message":"未认证"}` |

- 认证失败日志只记录原因，不记录令牌原文。
- `RequireAuth` 依赖 `TokenVerifier` 接口，测试用桩替换，便于后续接入登录路由与密钥轮换。
- 认证中间件目前只在单元测试中挂载，尚未注册到实际业务路由。

## 租户 RBAC

| 项 | 取值 |
|---|---|
| 引擎 | Casbin v3.11.0 |
| 请求模型 | `sub, dom, obj, act`，`dom` 即租户 |
| 角色定义 | `g = _, _, _`，角色绑定携带租户 |
| 匹配器 | `r.dom == p.dom && g(r.sub, p.sub, r.dom) && keyMatch2(r.obj, p.obj) && r.act == p.act` |
| 默认策略 | 仅 `allow`，无策略即拒绝（deny by default） |
| 跨租户 | 策略与角色绑定均带 `dom`，同名角色不跨租户继承 |
| 对象匹配 | `keyMatch2`，支持 `/api/v1/users/:id` 路径参数 |
| 动作匹配 | 精确匹配，`GET` 权限不能用于 `POST` |
| 权限失败响应 | 403 `{"code":"forbidden","message":"无权访问"}`；判定异常 500；缺少认证声明 401 |

- 模型通过 `go:embed` 嵌入二进制，避免运行时依赖外部文件路径。
- 写操作（授权、撤权、绑定、解绑）使用互斥锁，判定使用读锁，支撑并发读。
- 策略持久化到 `casbin_rule` 表（迁移 `0003_casbin_rule.sql`）：启动时由 SQL 适配器一次性加载到内存，之后 `GrantRole`/`RevokeRole`/`GrantPermission`/`RevokePermission` 借助 Casbin Auto-Save 增量写库。
- 写库采用「先持久化、后改内存」顺序：数据库失败时返回错误且内存策略保持不变，避免内存与存储不一致。
- 适配器 `LoadPolicy` 裁剪尾部空列，保证加载出的字段数量与运行时新增/撤销一致；空表视为无策略，维持默认拒绝。
- 所有租户共用一张 `casbin_rule` 表，租户隔离依赖模型 domain 匹配而非物理分表；`SavePolicy` 在事务内先清空再全量写入。
- `RequirePermission` 从认证上下文读取租户与用户，不接受客户端传入的租户参数。
- 权限判定拒绝时同步写 `authz.deny` / `authz` 审计，记录声明中的租户与用户、对象、动作、客户端地址、User-Agent 与请求 ID；审计失败只记运行日志，仍返回 403。缺少认证声明（401）与判定异常（500）不写审计（前者无租户，后者不是拒绝）。

## 登录闭环

| 端点 | 行为 |
|---|---|
| `POST /api/v1/auth/login` | 请求 `{"tenant_id","username","password"}`，成功返回 `token`、`token_type`、`expires_in` |
| `GET /api/v1/auth/me` | 经 Bearer 认证后返回 `tenant_id`、`user_id`、`expires_at` |

- 请求体上限 4096 字节；`tenant_id` 必须为 UUID；用户名上限 128 字节；密码上限 1024 字节。
- 用户不存在、密码错误、用户非 `active` 统一返回 401 `invalid_credentials` 与同一消息，避免用户枚举。
- 用户不存在时仍对固定 dummy 哈希执行一次 Argon2id 校验，降低响应时间侧信道。
- 登录与身份响应均设置 `Cache-Control: no-store`。
- 用户查询强制带 `tenant_id` 与 `deleted_at IS NULL`，不使用客户端可篡改的租户条件。
- JWT 密钥由 `Auth.JWTSecretEnv` 指定环境变量，启动时校验至少 32 字节；签发者、受众、TTL 来自 `Auth` 配置。
- 迁移文件 `deploy/migrations/0001_users.sql` 定义 `users` 表、状态检查约束、租户内唯一用户名与软删除索引。
- 登录成功与凭据失败同步写入 `audit_logs`（`auth.login` / `session`），记录租户、用户、结果、原因、客户端地址、User-Agent 与请求 ID。
- 审计写入失败只记录运行日志，不改变登录响应；审计事件不含密码、令牌或哈希。
- 客户端地址只取直连 `RemoteAddr`，不信任可伪造的转发头。
- 迁移文件 `deploy/migrations/0002_audit_logs.sql` 定义审计表与租户时间索引。

## 登录限流

| 项 | 取值 |
|---|---|
| 算法 | 令牌桶；Redis Lua 脚本内使用服务器时间原子判定，故障时降级为进程内令牌桶 |
| 速率 / 突发 | 默认 5 个/秒、10 个，由 `RateLimit` 配置 |
| 配置范围 | 速率 0.1～100、突发 1～1000、key 上限 100～100000 |
| Redis 键 | `aggrelay:ratelimit:login:v1:<客户端地址>`，含业务与版本作用域 |
| 键过期 | TTL = 桶回满耗时（向上取整）+ 60 秒，空闲键由 Redis 自动回收 |
| 降级 key 上限 | 默认 10000；达到上限先回收满桶，仍超限则拒绝新 key |
| 降级桶清理 | 每分钟清理已回满的桶；达到 key 上限时立即强制清理一次 |
| 超限响应 | 429 `{"code":"too_many_requests",...}`、`Retry-After: 1`、`Cache-Control: no-store` |
| 判定失败响应 | 503 `{"code":"rate_limiter_unavailable",...}`（失败关闭）；当前 Redis 实现带降级，正常不会触发 |
| 熔断 | Redis 连续失败 5 次打开熔断，冷却 10 秒；冷却结束放行一个探测请求，成功恢复、失败重新熔断 |
| 客户端地址 | 直连地址为回环时信任 Nginx 写入的 `X-Real-IP`（必须是合法 IP），否则只取 `RemoteAddr` |
| 作用范围 | 仅登录路由；Redis 可用时多实例共享计数，降级时为单进程计数 |

- Redis 脚本一次 `HMGET` + `HSET` + `PEXPIRE`，不会出现「先读后写」竞态；脚本使用 Redis `TIME`，避免多实例本地时钟偏差。
- Redis 连接失败、脚本错误或超时时自动降级到进程内令牌桶，登录接口仍可用但多实例保护退化为单实例；降级日志每 30 秒最多一条。
- 连续失败 5 次后打开熔断，10 秒冷却期内不再访问 Redis，直接走进程内降级，避免故障期间每个请求都等待连接超时；冷却结束只放行一个探测请求，成功则恢复共享限流，失败则重新熔断。
- 熔断状态为进程内单实例状态，各实例独立判定；阈值与冷却时间为代码常量，暂不提供配置项。
- 降级限流器不淘汰活跃桶，攻击者轮换大量地址时内存仍有明确上限，但可能连带拒绝新地址，需在目标机观察。
- 被限流的请求不写审计：审计事件要求租户标识，当前 429 发生在解析凭据之前。
- Redis 脚本原子性、TTL 与降级切换已在本机 Redis 7.4.11 上通过真实集成测试（共享桶、降级与 `FallbackLen` 断言）；目标 Redis 7.4.12 与浏览器/压测场景下的切换表现未验证。

## 并发保护

`internal/httpx/concurrency.go` 用共享信号量限制同时执行的 API 请求数，过载时快速拒绝而非排队，避免请求堆积耗尽内存与连接。

| 项 | 取值 |
|---|---|
| 配置 | `App.MaxInFlight`，默认 64 |
| 配置范围 | 1～`MaxConns`（128）；须低于 HTTP 连接上限，使过载在连接层之前被拒绝 |
| 实现 | 进程级共享 `chan struct{}` 信号量，`select` 非阻塞占位 |
| 超限响应 | 503 `{"code":"server_busy","message":"服务繁忙，请稍后重试"}`、`Retry-After: 1`、`Cache-Control: no-store` |
| 作用范围 | 仅 `/api/v1` 路由；`/healthz`、`/readyz`、`/metrics` 不受限 |

- 占位成功后在 `defer` 中释放，处理器 panic 也会归还额度，不会泄漏。
- 拒绝发生在中间件入口，早于认证与幂等处理，不占用数据库连接，也不写审计。
- 额度为进程级共享，不按路由或租户区分；如需更细粒度保护需后续按路由拆分信号量。
- 并发拒绝已计入 `aggrelay_concurrency_rejections_total`；未在目标机做并发压测，固定上限是否合适需实测调整。

## HTTP 原生中间件与访问日志

go-zero `rest` 为每条路由装配的原生中间件默认全部开启（`MiddlewaresConf` 各项默认值为 `true`），执行顺序为 Trace → Log → Prometheus → MaxConns → Breaker → Shedding → Timeout → Recover → Metrics → MaxBytes → Gunzip，之后才是应用通过 `Use` 注册的 RequestID、SecurityHeaders 与自定义保护。

| 项 | 取值 |
|---|---|
| 访问日志 | `Log: true`，由 `handler.LogHandler` 记录方法、路径、状态码与耗时；慢请求转为详细日志 |
| panic 恢复 | `Recover: true`，`handler.RecoverHandler` 捕获处理器 panic 并返回 500，进程不退出 |
| HTTP 指标 | `Prometheus: true` 按路由方法记录默认 HTTP 指标；`Metrics` 维护 go-zero 内部统计 |
| 超时与体积 | `Timeout: 20000` 毫秒；`MaxBytes: 104857600`（须不小于上传上限，登录与幂等接口另有更小上限）；整文件上传、分片上传、分片合并与下载四条路由以 `rest.WithTimeout(0)` 注册，跳过 go-zero 超时缓冲中间件，避免大文件整段进内存与 20 秒硬切断 |
| 连接与降载 | `MaxConns: 128`；`CpuThreshold: 900` 启用自适应降载，`Breaker` 按路由 5xx 比例熔断 |
| 自定义顺序 | 原生链路在最外层，`LimitConcurrency`、认证、限流、幂等在其内层执行 |

- 访问日志与 panic 恢复由 go-zero 默认开启，应用无需重复实现；关闭任一中间件都会让对应能力静默消失，`internal/config/config_test.go` 增加回归断言，避免示例配置误关闭。
- 原生 `Breaker`/`Shedding` 拒绝时直接写 503 且响应体为空，且发生在自定义中间件之前；这类 503 不带 `{"code":...}` 与 `Retry-After`，不在 API 契约 `ServiceUnavailable` 的错误码内，属于已知契约边界。
- 原生降载与熔断状态为进程内状态，阈值来自 `CpuThreshold` 与 go-zero 默认参数，未在目标机压测。

## 监控指标

`internal/metrics` 在 Prometheus 默认注册表注册业务计数器，与 `/metrics` 一并暴露；标签只使用固定枚举，避免请求参数造成基数膨胀。

| 指标 | 类型 | 标签 | 触发点 |
|---|---|---|---|
| `aggrelay_auth_failures_total` | Counter | `reason=missing_bearer/invalid_token` | Bearer 认证失败（401） |
| `aggrelay_ratelimit_rejections_total` | Counter | 无 | 登录限流拒绝（429） |
| `aggrelay_ratelimit_unavailable_total` | Counter | 无 | 限流判定失败（503） |
| `aggrelay_concurrency_rejections_total` | Counter | 无 | 并发额度耗尽（503） |
| `aggrelay_authz_denials_total` | Counter | 无 | 权限中间件拒绝（403） |
| `aggrelay_idempotency_replays_total` | Counter | 无 | 幂等键命中已完成记录并重放响应 |
| `aggrelay_idempotency_conflicts_total` | Counter | 无 | 同一幂等键用于不同请求（409） |

- 指标只覆盖拒绝与重放等关键事件，正常成功请求由 go-zero 默认 HTTP 指标与访问日志覆盖，避免为每个业务分支定义高基数标签。
- 计数在请求路径内同步自增，不影响响应；尚未接入告警阈值、仪表盘或真实抓取，`/metrics` 无鉴权，依赖回环监听约束访问边界。

## 管理员创建用户

| 项 | 取值 |
|---|---|
| 端点 | `POST /api/v1/users` |
| 保护 | Bearer 认证 + `RequirePermission(enforcer, recorder, "/api/v1/users", "POST")`，无策略默认拒绝 |
| 请求 | `{"username","password"}`；租户只取令牌声明，不接受请求体传入 |
| 用户名 | 去空白并转小写；3～128 字节；仅 ASCII 小写字母、数字、`.`、`_`、`-` |
| 密码 | 至少 8 个字符、最多 1024 字节；使用 Argon2id PHC 哈希存储 |
| 成功响应 | 201，返回 `tenant_id`、`user_id`、`username`、`status=active`；`Cache-Control: no-store` |
| 冲突响应 | 同一租户内用户名重复返回 409 `username_exists` |
| 审计 | 成功写 `user.create` / `user` 且记录新建用户标识；冲突写失败审计；审计失败不阻断 |

- 用户名大写会被转小写后写入，与迁移文件的大小写约定一致；含中文、空格或其他符号的用户名直接拒绝，避免 Unicode 同形字符造成重复账号。
- 创建路由已接入权限中间件；策略可从 `casbin_rule` 表加载并增量写库，授权管理接口与离线引导命令已补齐。数据库为空且尚未执行引导时，该端点仍固定返回 403。
- 当前没有租户表与外键，创建用户不会校验租户是否存在；角色分配通过授权管理接口完成。

## 授权管理与首个管理员引导

| 端点 | 权限对象 / 动作 | 请求体 |
|---|---|---|
| `POST /api/v1/authz/roles` | `/api/v1/authz/roles` / `POST` | `{"user_id","role"}` |
| `DELETE /api/v1/authz/roles` | `/api/v1/authz/roles` / `DELETE` | `{"user_id","role"}` |
| `POST /api/v1/authz/permissions` | `/api/v1/authz/permissions` / `POST` | `{"role","object","action"}` |
| `DELETE /api/v1/authz/permissions` | `/api/v1/authz/permissions` / `DELETE` | `{"role","object","action"}` |

- 四个端点均要求 Bearer 认证并叠加 `RequirePermission`；租户只取令牌声明，请求体中的 `tenant_id` 被忽略。
- `user_id` 必须为 UUID，服务端统一转为小写规范形式；角色去空白并转小写，只允许 ASCII 小写字母、数字与 `. _ -`，长度 1～64 字节。
- 权限对象必须以 `/` 开头、不超过 256 字节且只含可见 ASCII；动作不能为空、不超过 32 字节，按精确值匹配。
- 成功返回 204 且 `Cache-Control: no-store`；参数非法返回 400；持久化失败返回 500，且内存策略与数据库保持一致（先写库后改内存）。
- 角色绑定、解绑、权限授予、撤销均写 `audit_logs`：动作为 `authz.role.grant`、`authz.role.revoke`、`authz.permission.grant`、`authz.permission.revoke`，资源为 `authz`；成功与持久化失败都会记录，审计失败不阻断响应。
- 权限中间件拒绝请求时写 `authz.deny` / `authz` 失败审计，覆盖所有受 `RequirePermission` 保护的路由。

首个管理员通过离线命令 `cmd/aggrelay-bootstrap` 引导，不内置默认账号或密码：

```powershell
go run ./cmd/aggrelay-bootstrap -config configs/aggrelay-api.yaml `
  -tenant <租户UUID> -username admin -password-stdin
```

- 密码只从标准输入读取，不出现在命令行参数中；仅在需要新建用户时使用，复用已有同名 active 用户时忽略密码。
- 引导复用唯一连接池与 `SQLAdapter`：用户名不存在时创建 `active` 用户（Argon2id 哈希），随后绑定角色（默认 `admin`）并授予内置最小权限集：用户创建、角色绑定/解绑、权限授予/撤销，以及文件中心的 `/api/v1/files` `GET`/`POST`/`PUT`/`DELETE`（含上传、列表、下载、删除与分片上传共用路由），共 9 条授权。缺任一条都会使对应接口固定返回 403，本轮端到端验证即因最初缺少文件权限而失败并已修复。
- 重复执行结果一致（Casbin 增量写入幂等）；已存在同名但非 `active` 的用户会拒绝引导。
- 命令只加载数据库配置：需要 `AGGRELAY_DB_PASSWORD`，不要求 Redis 与 JWT 秘密。
- 角色绑定只校验 `user_id` 为 UUID，不校验目标用户是否存在于 `users` 表；错误绑定需要在策略表中人工清理。
- 复用已有用户时不会重置密码；忘记密码无法通过引导命令恢复。
- 当前没有租户表，引导不会创建或校验租户；`-tenant` 必须与后续登录使用的 `tenant_id` 一致。

## 幂等 Inbox

| 项 | 取值 |
|---|---|
| 作用路由 | `POST /api/v1/users`、`POST/DELETE /api/v1/authz/roles`、`POST/DELETE /api/v1/authz/permissions` |
| 请求头 | `Idempotency-Key`，8～128 字节，仅允许 ASCII 字母、数字与 `- _ . :` |
| 作用域 | `HTTP 方法 + 路径`，与租户、幂等键共同构成唯一约束 `(tenant_id, scope, idempotency_key)` |
| 请求摘要 | 请求体 SHA-256（上限 1 MiB）；同键不同摘要返回 409 `idempotency_key_reused` |
| 占位方式 | `INSERT ... ON CONFLICT DO NOTHING`，完全依赖 PostgreSQL 唯一约束，Redis 不参与正确性 |
| 处理中重复 | 返回 409 `idempotency_in_progress` 与 `Retry-After: 1`，不等待、不执行第二次 |
| 完成重放 | 重放首次状态码、响应体与 Content-Type，并加 `Idempotency-Replayed: true` |
| 失败语义 | 5xx 释放占位允许重试；2xx/4xx 写入完成记录，同一幂等键后续重放同一结果 |
| 保留周期 | 完成记录保留 7 天（`DefaultRetention`）；处理中租约为 1 分钟 |
| 清理策略 | 后台每小时批量删除 `expires_at` 已过期记录，单批 500 条 |
| 审计 | 同键不同请求写 `idempotency.conflict` / `idempotency` 失败审计；审计失败不改变 409 |

- 幂等中间件挂在 `RequireAuth` 与 `RequirePermission` 之后：未认证返回 401，无权限先被拒绝，只有被授权的请求才会占用幂等键，避免越权请求污染键空间。
- 租户只取令牌声明，不接受客户端传入；缺少或非法 `Idempotency-Key` 返回 400，不进入业务处理器。
- 请求体在中间件内读取并还原后再交给业务处理器，摘要计算与业务解析使用同一份字节。
- 完成记录写回失败时保留占位直到租约过期，避免立即重试造成重复副作用；该窗口内业务可能已成功但未记录结果，属于已知限制。
- 迁移文件 `deploy/migrations/0004_idempotency_keys.sql` 定义幂等表、唯一索引与过期清理索引；迁移未在 PostgreSQL 16 执行。

## 安全事件通道

认证失败（401）与限流拒绝（429）发生在解析租户之前，无法满足 `audit_logs.tenant_id NOT NULL`，因此使用独立 `security_events` 表，`tenant_id` 与 `user_id` 允许为空，不伪造租户。

| 项 | 取值 |
|---|---|
| 存储 | `security_events` 表（迁移 `0005_security_events.sql`） |
| 事件类型 | `auth.failure`（认证失败）、`ratelimit.reject`（限流拒绝） |
| 触发点 | `auth.RequireAuthWithEvents`（缺少 Bearer / 令牌校验失败）、`ratelimit.MiddlewareWithEvents`（超限 429） |
| 原因码 | `missing_bearer`、`invalid_token`、`rate_limit_exceeded`，均为固定枚举，不含错误细节 |
| 字段 | 事件标识、可空租户/用户、事件类型、方法、路径、原因、客户端地址、User-Agent、请求 ID、创建时间 |
| 禁止字段 | 令牌原文、密码、哈希与请求体一律不写入 |
| 保留期 | 90 天（`DefaultSecurityRetention`），后台每小时批量清理 1000 条 |
| 失败语义 | 同步写入，失败只记运行日志，不改变 401/429 响应 |

- 认证失败与限流拒绝事件只记录固定原因码，不保存令牌或校验器错误信息，避免安全事件本身成为凭据泄漏面。
- 限流判定自身失败（503 `rate_limiter_unavailable`）不是拒绝，不写安全事件，只记运行日志。
- 登录凭据失败仍写 `audit_logs` 的 `auth.login`（登录请求体含租户），权限拒绝仍写 `audit_logs` 的 `authz.deny`；两者与安全事件通道按数据归属分工，不重复写入。
- 客户端地址取自 `httpx.RemoteIP`（只认直连地址），不信任可伪造的转发头；限流 key 的 `X-Real-IP` 特例仅用于回环直连场景。
- 安全事件清理与幂等清理共用同一后台上下文，关闭流程先取消清理协程再关闭缓存与数据库。
- 迁移未在 PostgreSQL 16 执行，事件写入与批量清理仅由 `go-sqlmock` 验证 SQL 参数。

## 文件中心（最小骨架）

`internal/storage` 提供本地磁盘对象存储，`internal/filemeta` 提供元数据存取，`internal/api/files.go` 组装上传与下载处理器，`internal/fileretention` 负责已删除文件到期物理清理；二进制内容只落本地磁盘，PostgreSQL 只存元数据。

| 项 | 取值 |
|---|---|
| 端点 | `POST /api/v1/files`（流式上传）、`GET /api/v1/files`（分页列表）、`GET /api/v1/files/{id}`（下载，支持 Range 断点续传）、`GET /api/v1/files/by-hash/{sha256}`（秒传查询）、`DELETE /api/v1/files/{id}`（逻辑删除）、`POST /api/v1/files/{id}/restore`（撤销逻辑删除） |
| 保护 | Bearer 认证 + `RequirePermission(enforcer, recorder, "/api/v1/files", "POST"/"GET")`，无策略默认拒绝 |
| 存储接口 | `storage.Storage` 四方法：`PutObject`（流式写 + SHA-256）、`GetObject`、`DeleteObject`、`HeadObject`；`LocalStorage` 另有 `MoveObject` 供临时对象改名 |
| 流式处理 | 原始请求体即文件内容（非 multipart）；`http.MaxBytesReader` 包裹后边写临时文件边计算 SHA-256，不整体载入内存 |
| 大小上限 | `FileStorage.MaxUploadBytes`，默认 100 MiB、硬边界 1～1 GiB；启动校验要求 HTTP `MaxBytes` 不小于该值，超限统一返回 413 `file_size_too_large` |
| 落盘方式 | 先写同目录 `.upload-*` 临时文件并 fsync，再 `os.Rename` 原子落盘；超限或中途失败删除临时文件 |
| 对象键 | 服务端生成 `tenant_id/年月/uuid`（先写 `<tenant>/staging/<uuid>`，占位幂等键后改名），绝不拼接客户端文件名 |
| 键校验 | 拒绝空键、以 `/` 或 `\` 开头、包含 `..`、反斜杠、控制字符；只允许 `[a-z0-9-/]` 受控字符集，并做目录逃逸防御 |
| 元数据 | `files` 表（迁移 `0006_files.sql`）：`id`、`tenant_id`、`uploader_user_id`、`file_name`、`object_key`（唯一）、`sha256`、`size_bytes`、`content_type`、`status`、`created_at` |
| 查询隔离 | `GetByTenantAndID` 强制 `WHERE tenant_id = $1 AND id = $2`；跨租户访问与不存在统一返回 404 `file_not_found` |
| 秒传查询 | `GetByTenantUploaderAndHash` 强制 `tenant_id`、`uploader_user_id`、`sha256` 三条件并限定 `status = 'active'`，按 `created_at DESC` 取最新一条；摘要去空白、转小写后校验 64 位十六进制，非法返回 400 `invalid_file_hash`，未命中返回 404 `file_hash_not_found`；仅同租户同上传者可复用，跨用户去重未开放，只读元数据、不写审计、不要求幂等键 |
| 列表查询 | `ListByTenant` 强制 `WHERE tenant_id = $1 AND status = 'active'`，按 `created_at DESC, id DESC` 稳定排序；采用键集游标分页（`WHERE (created_at, id) < ($3, $4)`），`limit` 默认 50、范围 1～100，存储层多取一条判断是否还有下一页；`file_name` 为可选过滤，用 `POSITION(lower($2) IN lower(file_name)) > 0` 做大小写不敏感的字面子串匹配（1～255 字节合法 UTF-8、无控制字符）；游标由 `base64.RawURLEncoding` 编码 `RFC3339Nano|uuid`，不透明且服务端生成；参数非法返回 400 `invalid_request`；空结果返回 `items: []` 而非 `null`，响应含 `limit` 与 `next_cursor`（空串表示末页），只读元数据、不写审计 |
| 逻辑删除 | `MarkDeleted` 以 `UPDATE ... SET status = 'deleted', deleted_at = now() WHERE tenant_id = $1 AND id = $2 AND status = 'active'` 实现，影响行数为 0（不存在/跨租户/已删除）返回 404 `file_not_found`；路由叠加幂等中间件，成功 204 无响应体并写 `file.delete` 审计 |
| 撤销删除 | `Restore` 以 `UPDATE ... SET status = 'active', deleted_at = NULL WHERE tenant_id = $1 AND id = $2 AND status = 'deleted'` 实现；恢复前先 `GetByTenantAndID` 判状态并用 `HeadObject` 确认磁盘对象仍在，已被保留期清理则返回 409 `file_object_missing`；已 active 视为幂等成功返回 204 且不重复写审计；不存在/跨租户/非法标识/非 deleted 统一 404 `file_not_found`；路由叠加幂等中间件，成功 204 无响应体并写 `file.restore` 审计 |
| 对象清理 | 逻辑删除后以独立 3 秒超时尽力删除磁盘对象，失败只记运行日志、不改变 204 响应；残留对象由保留期物理清理与后续对账处理 |
| 保留期物理清理 | `internal/fileretention` 后台协程按 `FileStorage.PurgeIntervalMinutes` 运行：`ListPurgeCandidates` 选出 `status='deleted'` 且 `deleted_at < cutoff` 的文件，先删磁盘对象、再 `DeletePurged` 物理删除元数据；对象删除失败保留元数据待下轮重试，成功写 `file.purge` 审计；保留期由 `FileStorage.PurgeRetentionHours` 配置（默认 168 小时），单批 100、单轮最多 10 批 |
| staging 残留清理 | `LocalStorage.PruneStaging` 只遍历 `root/<tenant>/staging` 三级固定结构，删除修改时间早于截止时间的普通文件，跳过目录与符号链接，绝不触碰正式对象；`fileretention.RunStagingCleanup` 启动先跑一轮、之后每小时执行，staging 保留期为 1 小时 |
| 磁盘对账 | `fileretention.RunReconcile` 每 6 小时执行：`LocalStorage.WalkObjects` 扫描 `root/<tenant>/<年月>` 正式对象，再按 `object_key` keyset 分页比对 `files` 表；磁盘有而元数据无且超过 24 小时宽限期的孤儿对象，删除前用 `ExistsObjectKey` 复核后删除并写 `file.purge`（原因 `reconciled_orphan:`）；元数据有而磁盘无只计数并记日志，**不自动删除元数据**避免挂载异常误删 |
| 展示文件名 | `X-File-Name` 请求头：1～255 字节合法 UTF-8，拒绝 CR/LF 与控制字符；仅作展示，不参与对象键拼接 |
| Content-Type | 缺省 `application/octet-stream`，上限 128 字节 |
| 上传幂等 | 复用幂等 Inbox 的 `Store.Claim/Complete/Release`：内容 SHA-256 作请求摘要，同键不同内容 409 `idempotency_key_reused`，同键同内容完成后重放首次响应，处理中 409 `idempotency_in_progress` 与 `Retry-After: 1` |
| 幂等集成方式 | 不复用 `idempotency.Middleware`（它会缓冲整个请求体且上限 1 MiB，与流式上传冲突），在 handler 内基于同一 Store 集成；失败路径（占位失败、元数据失败）删除对象并释放占位 |
| 下载响应 | 按元数据设置 `Content-Type`、`Content-Disposition: attachment; filename*=UTF-8''<RFC 5987 编码>`（CR/LF 一律编码，杜绝响应头注入），再由 `http.ServeContent` 流式输出：声明 `Accept-Ranges: bytes`，携带合法 `Range` 返回 206 与 `Content-Range`，范围不可满足返回 416 并回显 `bytes */<size>`，未携带 `Range` 返回 200 全量 |
| 审计 | 成功上传写 `file.upload`/`file`，成功下载写 `file.download`/`file`，成功删除写 `file.delete`/`file`，成功恢复写 `file.restore`/`file`，到期物理清理写 `file.purge`/`file`；同键不同内容复用 `idempotency.conflict`/`idempotency` 失败审计；审计失败不阻断响应，不含文件内容、密码或令牌 |
| 只读接口 | 下载、列表与秒传查询均为只读 GET，不接幂等键 |

- 存储根目录来自 `FileStorage.RootDir`（默认 `./data/files`），启动时创建；正式对象不进入任何静态服务目录，`/metrics`、`/healthz`、`/readyz` 行为不变。
- 上传/下载路由与现有写路由同构：`limitAPI` → `RequireAuthWithEvents` → `RequirePermission` → 处理器，共享 `App.MaxInFlight` 并发额度，未单独隔离。
- 元数据插入失败时删除已落盘对象并释放幂等占位，允许同键重试；进程崩溃可能残留 staging 对象与处理中占位，后者由 1 分钟租约兜底，前者需人工清理（见已知限制）。
- 迁移文件 `0006_files.sql`（阶段编号顺延，`0005` 已被安全事件表占用）定义 `files` 表、状态/长度检查约束与 `(tenant_id, created_at DESC)` 索引；`0007_files_soft_delete.sql` 放开状态约束为 `active`/`deleted`；`0008_files_deleted_at.sql` 增加 `deleted_at` 列、回填历史删除记录并建立仅覆盖 `status='deleted'` 的部分索引；迁移未在 PostgreSQL 16 执行。
- 物理清理、staging 清理与磁盘对账协程和幂等、安全事件清理共用同一后台上下文，关闭时先取消协程再关闭数据库；保留期清理单轮最多 10 批，避免长期占用连接。

## 分片上传与断点续传

按 [ADR-0003](../../decisions/ADR-0003-分片上传与断点续传.md) 实现自定义协议（非 TUS），PostgreSQL 为状态权威，Redis 不参与状态正确性。`internal/upload` 提供会话与分片存取，`internal/api/uploads.go` 组装五个端点，`internal/upload/cleanup.go` 负责过期会话清理。

| 项 | 取值 |
|---|---|
| 端点 | `POST /api/v1/files/uploads`（创建会话）、`GET /api/v1/files/uploads/{upload_id}`（查询状态与已传分片）、`PUT /api/v1/files/uploads/{upload_id}/parts/{index}`（上传分片）、`POST /api/v1/files/uploads/{upload_id}/complete`（合并完成）、`DELETE /api/v1/files/uploads/{upload_id}`（取消） |
| 保护 | 均为 `limitAPI` → `RequireAuthWithEvents` → `RequirePermission(enforcer, recorder, "/api/v1/files", 对应方法)`；创建、完成、取消叠加幂等中间件，分片 PUT 在处理器内集成幂等 |
| 状态权威 | 迁移 `0009_upload_sessions.sql` 定义 `upload_sessions`（含 `status`、`expires_at`、`completed_file_id`）与 `upload_parts`（主键 `(upload_id, part_index)`），SQL 强制 `tenant_id` 与 `uploader_user_id` 过滤 |
| 状态机 | `uploading` → `merging` → `completed`；`uploading` 可转 `canceled`；超过有效期由清理协程转 `expired` |
| 分片大小 | 缺省取 `FileStorage.ChunkSizeBytes`（默认 8 MiB）；显式指定范围 1 MiB～64 MiB 且不得大于 `size_bytes`；默认分片大于文件时钳制为文件大小，避免空分片 |
| 分片数量 | 1～1024；超出返回 400 `invalid_upload_request` |
| 会话有效期 | `FileStorage.UploadSessionTTLHours`，默认 24 小时、范围 1～168 小时；过期读写返回 410 `upload_expired` |
| 分片对象键 | `root/<tenant>/chunks/<upload_id>/<index>`，由服务端生成；`chunkObjectKey` 不接受客户端路径 |
| 分片写入 | 先流式写入 `<tenant>/staging/<uuid>` 并同步计算 SHA-256，登记 `upload_parts` 成功后才 `MoveObject` 到分片目录，避免并发不同内容互相覆盖；失败删除临时对象并释放幂等占位 |
| 分片幂等 | 请求摘要取分片内容 SHA-256：同键同内容重放首次响应，同键不同内容 409 `idempotency_key_reused`，处理中 409 `idempotency_in_progress`；同片同摘要 204，不同摘要 409 `chunk_conflict`，绝不覆盖既有分片 |
| 分片校验 | 分片字节数必须等于预期大小（仅最后一片可小于 `chunk_size`），不符 400 `upload_size_mismatch`；可选 `X-Chunk-SHA256` 与服务端计算值不一致返回 400 `invalid_chunk_hash`；超过预期大小 413 `file_size_too_large` |
| 断点续传查询 | `GET` 对每个已登记分片执行 `HeadObject`，记录存在而磁盘对象缺失的编号不返回并尽力删除对应记录，客户端只需补传这些编号 |
| 合并串行化 | `BeginMerge` 在事务内 `SELECT ... FOR UPDATE` 后把 `uploading` 原子转为 `merging`，状态不符或已过期回滚；不持锁执行流式合并 |
| 合并方式 | 按编号顺序打开分片对象，`io.MultiReader` 有界缓冲写入 staging 临时对象，校验总大小与（若声明的）完整摘要后 `MoveObject` 为正式对象键，再写入 `files` 元数据 |
| 合并失败 | 大小不符 409 `upload_size_mismatch`，摘要不符 409 `upload_checksum_mismatch`；任一失败均回退 `merging` → `uploading` 并清理临时对象，允许修复后重试 |
| 完成幂等 | 已完成会话再次 complete 返回 201 与既有元数据并加 `Idempotency-Replayed: true`；`MarkCompleted` 失败只记运行日志，文件已可用 |
| 取消幂等 | `canceled` 再次取消返回 204 且不重复写审计；`merging`/`completed` 等状态返回 409 `upload_state_conflict` |
| 过期清理 | `upload.RunCleanup` 启动先跑一轮、之后按 `FileStorage.UploadCleanupIntervalMinutes`（默认 60、范围 1～1440）运行：逐个 `RemoveChunks` 后把 `uploading`/`merging` 会话标记 `expired`，成功写 `file.upload.expire` 审计，单批 100 条 |
| 审计 | 创建写 `file.upload.create`，分片写 `file.upload.chunk`，取消写 `file.upload.cancel`，过期写 `file.upload.expire`，合并完成沿用 `file.upload`；失败不阻断主流程 |
| 与清理的边界 | `WalkObjects` 跳过 `chunks` 目录，staging 清理只处理 `<tenant>/staging`，磁盘对账只扫描 `<tenant>/<年月>` 正式对象，避免误删进行中的分片 |

- 分片 PUT 不复用幂等中间件：中间件会缓冲整个请求体且上限 1 MiB，与最大 64 MiB 的分片冲突；处理器内使用同一 `idempotency.Store` 的 `Claim/Complete/Release`，语义保持一致。
- `POST /api/v1/files/uploads` 的 JSON 请求体上限 4096 字节并拒绝未知字段；`content_type` 缺省 `application/octet-stream`、上限 128 字节。
- 跨租户、跨用户、非法会话标识与不存在统一返回 404 `upload_not_found`，避免存在性探测；分片编号必须是纯十进制非负整数，否则 400 `invalid_upload_request`。
- 合并完成后尽力 `RemoveChunks` 清理分片目录，失败只记运行日志，残留由过期清理与人工兜底；`chunk_count` 超过 1024 或分片大小越界在创建阶段即拒绝。
- 多实例并发完成由行锁串行化；过期清理与磁盘对账为进程内协程，多实例同时运行会对同一批会话重复尝试（依赖操作幂等，未做分布式锁）。
- 迁移 `0009_upload_sessions.sql` 未在 PostgreSQL 16 执行，会话与分片 SQL 仅由 `go-sqlmock` 验证。

## 任务中心

迁移 `0010_tasks.sql` 定义 `tasks` 与 `task_receipts`，`internal/task` 提供租户隔离存取与状态机，`internal/api/tasks.go` 组装七个端点。

| 项 | 取值 |
|---|---|
| 端点 | `POST /api/v1/tasks`（下达）、`GET /api/v1/tasks`（列表）、`GET /api/v1/tasks/{id}`（详情含回执）、`POST /api/v1/tasks/{id}/receipts`（提交回执）、`POST /api/v1/tasks/{id}/accept`、`/reject`、`/cancel` |
| 保护 | 均为 `limitAPI` → `RequireAuthWithEvents` → `RequirePermission(enforcer, recorder, "/api/v1/tasks", 对应方法)`；四个 POST 端点叠加幂等中间件，GET 为只读不接幂等键 |
| 租户与主体 | 租户、创建人、提交人均取自令牌声明，忽略请求体中的租户与用户标识 |
| 状态机 | `pending` → `submitted`（仅负责人提交回执，`pending`/`rejected` 可提交）→ `accepted` 或 `rejected`（仅创建人）；创建人可把 `pending`/`submitted` 转为 `canceled`；`accepted` 与 `canceled` 为终态 |
| 并发控制 | 状态迁移在事务内 `SELECT ... FOR UPDATE` 锁行，执行人校验后以 `version` 条件更新并 `RETURNING`，版本不一致或状态不符返回 409 `task_state_conflict` |
| 权限错误 | 负责人与创建人不匹配返回 403 `forbidden_actor`；跨租户、非法 UUID 与不存在统一返回 404 `task_not_found` |
| 字段约束 | 标题 1～200 字节、描述不超过 4000 字节、回执 1～4000 字节，均拒绝控制字符或 NUL；`due_at` 可空 |
| 分页 | `GET /api/v1/tasks` 复用文件列表的不透明键集游标，按 `(created_at, id)` 倒序；`limit` 缺省 50、范围 1～100，`status` 可选，非法参数 400 `invalid_request` |
| 回执查询 | 详情接口返回全部回执（上限 100 条），按创建时间正序 |
| 审计 | 成功与失败均写 `task.create`、`task.receipt.submit`、`task.accept`、`task.reject`、`task.cancel`，资源为 `task`；审计失败只记运行日志，不改变响应 |

- 复合外键 `(tenant_id, task_id)` 指向 `tasks(tenant_id, id)` 并 `ON DELETE CASCADE`，从数据库层阻止跨租户回执。
- 任务列表与详情只按声明租户查询，不提供跨租户查询入口；分页游标由服务端编码，客户端不可解析或篡改。
- 本机 PostgreSQL 15.17 集成测试覆盖创建、跨租户不可见、负责人与创建人权限、`submitted→accepted`、`rejected` 重提、取消、重复操作冲突、分页排序与状态过滤，以及两个并发提交仅一个成功。
- 任务创建与状态迁移已在同一事务追加 Outbox 事件；尚未实现通知推送、到期提醒与多实例实时同步，真实进程端到端调用未执行。

## 事件中心与 Webhook Inbox

迁移 `0011_event_outbox_webhook_inbox.sql` 定义 `sys_event_outbox`、`sys_event_inbox` 与 `sys_webhook_inbox`，`internal/event` 提供事务内追加、领取、投递与重试，`internal/webhook` 提供 HMAC 校验与入站落库，`internal/api/events.go` 与 `internal/api/webhooks.go` 组装三个端点。

| 项 | 取值 |
|---|---|
| 端点 | `GET /api/v1/events`（列表）、`POST /api/v1/events/{id}/retry`（死信/失败重试）、`POST /api/v1/webhooks/{tenant_id}/{provider}`（公开回调） |
| 保护 | 事件接口为 `limitAPI` → `RequireAuthWithEvents` → `RequirePermission(enforcer, recorder, "/api/v1/events", 对应方法)`，重试叠加幂等中间件；回调接口不套 Bearer，仅受 `limitAPI` 与签名校验保护 |
| Outbox 状态机 | `pending` → `delivering` → `delivered` / `failed`；`failed` 超过重试上限转 `dead`，可由重试接口或后台重投恢复为 `pending` |
| 领取语义 | `ClaimBatch` 使用 `FOR UPDATE SKIP LOCKED` 领取 `pending`/到期 `failed`，按 `available_at` 排序，租约到期未标记可被再次领取，多实例不会重复领取同一行 |
| 唯一约束 | `(tenant_id, source_system, source_event_id)` 保证同一业务事件只入队一次；冲突按幂等处理，不产生重复事件 |
| Inbox 去重 | `(tenant_id, consumer_name, event_id)` 唯一，`InsertInbox` 返回是否首次，重复投递直接跳过 |
| Webhook 校验头 | `X-Webhook-Event-Id`、`X-Webhook-Event-Type`、`X-Webhook-Event-Version`、`X-Webhook-Timestamp`、`X-Webhook-Nonce`、`X-Webhook-Signature` |
| 签名算法 | `sha256=<hex>`，HMAC 内容为 `<timestamp>.<METHOD>.<path>.<event_id>.<event_type>.<event_version>.<nonce>.<原始请求体>`；时间窗由 `Webhook.TimestampToleranceSeconds` 控制（默认 300、范围 30～900）；当前仅接受 `event_version=1` |
| 回调去重 | `(tenant_id, provider, external_event_id)` 唯一；首次接收返回 202 并同事务写入 Outbox，重复返回 200 `duplicate` |
| 回调上限 | 请求体 64 KiB，超出拒绝；租户 UUID 与 provider 令牌在触库前校验 |
| 任务联动 | 任务创建、回执提交、验收、驳回、取消在同一事务追加 `task.created`、`task.receipt.submitted`、`task.accepted`、`task.rejected`、`task.canceled`，`source_event_id` 为 `<taskID>:<version>` |
| 保留期 | 事件与回调记录默认保留 30 天，后台协程每小时清理一批（单批 500 条） |
| 审计 | 事件重试写 `event.retry`，回调接收写 `webhook.receive`；审计失败不阻断主流程 |

- 回调路由以路径中的 `tenant_id` 标识租户，真实性由 HMAC 签名保证；尚未实现上游系统注册表与按租户密钥轮换，当前只有一把全局密钥。
- 密钥未配置时服务仍可启动，回调接口返回 503 `webhook_not_configured`，事件接口不受影响。
- 事件列表不返回 `payload`，避免业务明细通过列表扩散；单页上限 100，`status` 可选，非法参数 400 `invalid_request`。
- 仅 `failed`/`dead` 可重试，其他状态返回 409 `event_not_retryable`；跨租户、非法 UUID 与不存在统一返回 404 `event_not_found`。
- Outbox 投递 Worker 与通知中心已实现（见下节）；事件写入 Outbox 后由 Worker 至少投递一次分发给注册消费者，当前消费者为任务通知，外部系统投递与调度中心仍未实现。

## Outbox 投递与通知中心

| 项 | 说明 |
| --- | --- |
| 投递 Worker | `internal/event.Worker` 后台循环领取 `sys_event_outbox` 中到期事件（`FOR UPDATE SKIP LOCKED` + 租约），分发给实现 `event.Consumer` 的消费者；全部成功标记 `delivered`，任一失败按指数退避重试，超过 `MaxAttempts` 转 `dead` 并自增 `aggrelay_event_failed_total`/`aggrelay_event_dead_total`，成功投递自增 `aggrelay_event_delivered_total`；无匹配消费者的事件直接标记已投递避免堆积；上下文取消时不改变进行中事件状态，留待租约到期重投 |
| 配置 | `EventWorker` 段（`PollIntervalMs`/`BatchSize`/`LeaseSeconds`/`MaxAttempts`/`BackoffBaseSeconds`/`BackoffMaxSeconds`），全部可选并带默认值，`Config.Validate` 会为未设置字段填默认值后再校验范围 |
| 通知存储 | `internal/notify.PostgresStore`：`notifications` 表（迁移 `0012_notifications.sql`），`INSERT ... ON CONFLICT DO NOTHING` 依赖唯一约束 `(tenant_id, user_id, source_event_id)` 实现幂等去重；列表按 `(created_at, id)` 倒序键集游标分页，支持 `status` 过滤；`MarkRead` 不加状态过滤以保证重复调用幂等成功；90 天保留、每小时单批 500 条清理 |
| 通知消费者 | `notify.TaskNotificationConsumer` 处理 `task.` 前缀事件，为 `assignee_user_id` 与 `creator_user_id` 各写一条通知（去重、跳过空值）；载荷解析失败记日志并返回 nil，避免毒消息永久重试 |
| 接口 | `GET /api/v1/notifications`（当前用户分页列表，含 `unread_count`，`Cache-Control: no-store`）、`POST /api/v1/notifications/{id}/read`（标记已读，写 `notification.read` 审计，要求幂等键）；均经 `RequireAuthWithEvents` 与 `RequirePermission("/api/v1/notifications", 对应方法)` 保护，SQL 强制 `tenant_id` 与 `user_id` 过滤；非法或不存在标识统一 404 `notification_not_found` |
| 装配 | `app.New` 启动 `worker.Run` 与 `notifyStore.RunCleanup` 等 9 个后台协程，统一纳入 `WaitGroup`；HTTP 停止后取消 `cleanupCtx`，等待协程退出或关闭超时后才关闭缓存与数据库 |

- 本机 PostgreSQL 15.17 集成测试与进程端到端验证通过：任务下达 → Worker 投递 → 负责人与创建人各收到通知 → 标记已读（幂等重放）→ 未读数递减 → 回执与验收通知出现 → `/metrics` 中 `aggrelay_event_delivered_total` 大于 0；同机双 Worker 实例与同机跨进程双 API 并发投递均已验证不产生重复通知；API 强制终止后 `pending` 事件重启恢复、同事件强制重放仍保持通知去重也已通过；目标 PostgreSQL 16/PgBouncer 与跨机多实例仍未验证。

## API 契约

`docs/api/openapi.json` 以 OpenAPI 3.1.0 描述当前已实现的 33 个操作：存活/就绪/指标、登录、当前身份、用户创建、四个授权变更接口，文件流式上传、分页列表、下载、按摘要秒传查询、逻辑删除、撤销删除与五个分片上传操作，任务下达、列表、详情、回执提交与验收/驳回/取消七个任务操作，事件列表、事件重试与 Webhook 回调接收，以及通知列表与通知标记已读。

- 使用 JSON 格式而非 YAML，Node 内置 `JSON.parse` 即可校验，不新增 YAML 或 JSON Schema 依赖。
- `tests/gates/openapi.test.mjs` 校验：契约路由与 `internal/app/app.go` 注册路由完全一致（go-zero `:id` 与契约 `{id}` 统一归一化后比较）；受保护接口声明 `bearerAuth`；`POST/PUT/PATCH/DELETE` 的 `/api/v1` 写接口要求 `Idempotency-Key` 且包含 409/413（登录与 `/me` 排除；只读 GET 下载只要求 Bearer 认证）；文档内 `$ref` 均可解析；所有错误码均在 Go 源码中真实使用；服务器地址必须为回环。
- 契约覆盖已实现能力，包括事件查询/重试与 Webhook 回调；未与真实服务做请求/响应联调，也未执行完整 OpenAPI Schema 校验或由契约生成代码。
- 错误响应统一为 `{"code","message"}`，`code` 用于客户端分支，`message` 为中文提示；限流与幂等附加的 `Retry-After`、`Idempotency-Replayed` 已在契约中声明。
- 所有 `/api/v1` 接口在契约中声明 503 `ServiceUnavailable`：并发额度耗尽为 `server_busy`，登录限流判定不可用为 `rate_limiter_unavailable`。

## 已验证命令

```powershell
gofmt -w ./internal ./cmd
go build ./...
go vet ./...
go test ./...
go test -race ./...
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs
```

本机结果：全部通过，23 个包（21 个含测试、2 个入口包无测试），Node 静态门禁 22 项通过（含 OpenAPI 契约 7 项）。Go 工具链为 1.27.4（`go.mod` 已锁定）。认证模块覆盖哈希/校验往返、随机盐、非法 PHC 格式、超大 Argon 参数、超长密码、JWT 过期、错误 issuer/audience、篡改签名、HS512 拒绝、缺失租户声明、非 Bearer 请求与 401 响应。授权模块覆盖默认拒绝、角色绑定、跨租户隔离、路径参数匹配、动作隔离、撤权、参数校验、并发读写与中间件 401/403/500；策略持久化适配器覆盖启动加载、空表默认拒绝、加载失败、增量写库参数、撤权删除条件、持久化失败不改内存、全量保存事务提交与失败回滚、按条件删除与字段数上限。登录闭环覆盖成功签发、错误密码、用户不存在、非 active、非法 UUID、空字段、超长密码、超大请求体、存储错误、签发失败与成功/失败审计。审计模块覆盖参数绑定、匿名失败、按字符截断、非法事件与数据库错误。限流模块覆盖突发耗尽、按时间回填、回填不超过突发上限、key 隔离、key 上限与满桶回收、429 响应头与响应体、客户端地址取值与伪造转发头、非法配置与并发访问；Redis 共享限流覆盖脚本下发、键前缀、速率/突发/TTL 参数、返回 0/1 判定、Redis 故障时降级到进程内突发额度并持续尝试 Redis、空 key 不访问 Redis、非法构造参数、TTL 计算与判定失败返回 503；Redis 熔断覆盖连续失败达到阈值后打开、冷却期内拒绝、冷却结束只放行一个探测、探测成功恢复与探测失败重新熔断，以及熔断期间不访问 Redis。用户创建覆盖管理员成功写入（租户取自声明、用户名归一化、密码哈希可校验）、用户名冲突 409、非法用户名/密码/JSON/超大请求体、存储错误 500、未认证 401、审计失败不阻断，以及 SQL 参数绑定与唯一冲突映射。授权管理覆盖四类变更的 204 响应与审计、请求体租户被忽略、非法 JSON/UUID/角色/对象/动作 400、持久化失败 500 与失败审计、未认证 401，以及审计失败不阻断。权限中间件覆盖拒绝时写入 `authz.deny` 审计、审计失败仍返回 403、放行请求不写拒绝审计。首个管理员引导覆盖新建用户（密码哈希可校验）、复用 active 用户、拒绝非 active 用户、非法参数、弱密码、存储/创建/授权失败传播与内置最小权限集。幂等 Inbox 覆盖新键原子占位、已完成记录重放、同键不同摘要 409 与冲突审计、处理中 409 与 `Retry-After`、5xx 释放占位、占位失败快速失败、写回失败不改变业务响应、缺少/非法幂等键 400、缺少认证 401、超过 1 MiB 请求体 413，以及存储层唯一冲突查询、过期记录接管、租约丢失、清理批量删除与过期调度。安全事件通道覆盖认证失败（缺少 Bearer / 令牌校验失败）写入事件、合法令牌不写事件、记录器失败不阻断 401、匿名事件不带租户，限流拒绝写入事件、判定失败（503）不写事件、记录器失败仍返回 429，以及事件类型/标识校验、User-Agent 与请求 ID 按字符截断、数据库错误与批量清理。并发保护覆盖满额立即返回 503 且不阻塞、额度释放后可再次进入、处理器 panic 仍释放额度、并发峰值不超过上限。业务指标覆盖各计数器按预期自增，以及经默认注册表采集时全部指标可见（认证失败按 `missing_bearer`/`invalid_token` 分组，限流拒绝、限流判定失败、并发拒绝、授权拒绝、幂等重放与冲突各一个计数器）。文件保留期清理覆盖到期文件先删对象再物理删除元数据并写 `file.purge` 审计、对象删除失败保留元数据、对象已不存在仍清理元数据、元数据已消失不计数不写审计、候选查询失败返回 0、无候选、上下文取消与调度协程随上下文退出；`filemeta` 补充候选查询与物理删除的 sqlmock 成功、未命中、非法参数与 SQL 过滤断言。staging 残留清理覆盖只删过期 staging 文件、保留未过期与正式对象、空截止时间拒绝、上下文取消立即返回与空根目录返回零；调度协程覆盖取消前先执行一轮与空清理器直接返回。磁盘对账覆盖过期孤儿对象删除并写审计、宽限期内孤儿保留、删除前复核仍被引用则跳过、元数据指向缺失对象只计数、遍历失败不查询元数据、上下文取消不统计、对象键 keyset 分页与租户标识解析。分片上传覆盖会话创建（默认分片钳制、显式分片越界、非法 JSON/未知字段、非法文件名、超大文件）、完整上传合并与 `file.upload` 审计、重复完成重放、分片 PUT 首次与幂等重放、同片同摘要 204 与不同摘要 409、分片大小与 `X-Chunk-SHA256` 校验、缺片与摘要不符回退、过期与不存在、取消幂等、查询会话跳过磁盘缺失分片与构造参数校验；`internal/upload` 覆盖会话创建与查询、`AddPart` 冲突返回既有摘要、`BeginMerge` 状态冲突与过期、过期会话列表参数与摘要归一化。任务中心覆盖状态合法性、创建参数校验（非法 UUID、空/换行/超长标题、NUL 与超长描述、非 pending 状态）、列表参数校验、回执参数校验与状态迁移非法标识，以及 HTTP 处理器的创建成功与非法输入、列表游标与状态传递、详情 404、越权提交 403、状态冲突 409 与验收成功 200 及审计。事件中心覆盖默认值、非法标识/非法状态/超长字段/超大载荷校验与 Inbox 校验，HTTP 处理器覆盖键集游标、状态过滤、非法状态、重试 404/409/成功审计与非法标识。Webhook 覆盖合法签名、篡改、过期时间戳、版本不支持、缺头/坏签名、弱密钥与时间窗配置，处理器覆盖首次 202、重复 200、签名失败 401、未配置 503、非法租户/提供方与存储失败。真实依赖集成测试覆盖用户存储、审计与安全事件、Casbin 策略持久化、文件元数据、上传会话、任务与回执存储、Outbox 生命周期与 Inbox 去重、Webhook 入站与任务事务内 Outbox、幂等 Inbox 与 Redis 限流脚本，由 `AGGRELAY_TEST_DATABASE_URL` 与 `AGGRELAY_TEST_REDIS_ADDR` 门控，未设置时自动跳过。

## 未验证与限制

- 已在本机隔离的临时 PostgreSQL 15.17 与 Redis 7.4.11 上完成连接、迁移、真实依赖集成测试与进程级端到端验证。2026-12-01 另在 WSL2 Ubuntu 24.04 LTS 上用生产 systemd 单元完成目标版本（PostgreSQL 16.16 + PgBouncer transaction 池 + Redis 7.4.12 + Nginx 1.30.8）部署、迁移、登录/任务端到端、幂等重放、`systemctl restart` 优雅关闭、备份恢复与依赖故障注入；WSL2 非真实独立服务器，逐功能集成测试仍以本机 15.17 为主，跨机、生产压测与 RPO/RTO 未验证。
- go-zero `rest` 在 Windows 上不处理进程信号，关闭流程由应用自身监听信号；2026-12-01 已在 WSL2 Linux 的生产 systemd 单元上通过 `systemctl restart` 观测到 Worker 停止→资源按序关闭→新进程启动，仍缺真实独立服务器的时序与并发压测。
- go-zero 内置关闭监听与信号强杀窗口已通过 `proc.SetTimeToForceQuit` 延长，仍需在目标机验证实际时序。
- 端口被占用时 `rest` 会 panic 退出，属于快速失败，未做友好降级。
- 已用 `govulncheck` 扫描 Go 模块漏洞，升级 OpenTelemetry 等模块后可达漏洞为 0；未执行系统软件包与供应链许可证检查，未做性能压测和目标环境故障注入；本机依赖停止恢复与 API 强制终止恢复不能替代目标环境验证。
- Argon2id 参数与 JWT 校验逻辑仅有单元测试，未在目标机做高并发登录压测。
- RBAC 策略已持久化到 `casbin_rule` 表并在启动时加载，但尚无多实例策略变更通知与缓存失效，多实例同时变更需人工协调。
- 迁移 `0001`～`0012` 已在本机隔离的临时 PostgreSQL 15.17 上按序执行成功，并已于 2026-12-01 在 WSL2 Ubuntu 24.04 的 PostgreSQL 16.16 上重新执行成功（15 张表、45 个索引、62 个约束/40 个 CHECK、12 条迁移记录）；迁移工具 `cmd/aggrelay-migrate` 会额外建立 `schema_migrations` 版本表。WSL2 非真实独立服务器。
- 用户存储、审计写入、安全事件、Casbin 策略持久化、文件元数据、上传会话、任务与回执存储以及幂等存储已在本机 PostgreSQL 15.17 上通过环境变量门控的真实驱动集成测试（含租户隔离、唯一冲突、游标分页、行锁串行化与重启加载）；WSL2 上经 PgBouncer transaction 池完成登录/任务/幂等/通知端到端，但逐功能集成用例未全部在 PG16 重跑，高并发与字符集未压测。
- 用户名统一小写与 ASCII 字符集已在写入侧强制；中文等非 ASCII 用户名暂不支持，需业务确认后再调整。
- 用户创建没有租户存在性校验（尚无租户表）；迁移未执行且未运行引导命令时，`POST /api/v1/users` 与授权管理端点固定 403。
- 离线引导命令已在本机 PostgreSQL 15.17 上真实执行，生成 9 条授权并成功登录与访问受保护接口；授权管理处理器仍由单元测试与 `go-sqlmock` 覆盖。多实例部署时，引导或授权变更写入的策略不会通知其他实例，需要重启或人工协调。
- 审计为同步写入，授权变更与权限拒绝已接入 `audit_logs`；认证失败与限流拒绝已接入独立安全事件通道；读取类操作按规范不纳入高频逐条审计，由访问日志覆盖。保留期清理、归档与高并发写放大未验证。
- 安全事件表随 0012 迁移已在 WSL2 PostgreSQL 16.16 执行；事件写入与保留期清理已在本机 PostgreSQL 15.17 真实验证，WSL 端到端未单独重跑安全事件用例，90 天保留期与每小时清理的实际开销未压测。
- 幂等 Inbox 已在本机 PostgreSQL 15.17 上通过真实集成测试（唯一约束占位、冲突返回既有记录、租约接管、过期清理），但未在目标 PostgreSQL 16 执行迁移或并发压测；`ON CONFLICT` 原子性与唯一索引在 PgBouncer 事务池下的表现待验证。
- 处理中记录依赖 1 分钟租约判断进程异常退出，未实现「等待首个请求完成」的同步语义；完成记录写回失败时可能出现业务已成功但无法重放的窗口。
- 幂等仅覆盖当前写接口（含任务写接口）与文件上传，未接入 Webhook Inbox 与事件消费去重；Redis 未用于幂等加速（按规范不得作为关键唯一保障）。
- 过期清理由进程内后台协程每小时执行，未验证多实例并发清理的开销与锁竞争。
- 文件中心为最小骨架：秒传已实现同租户同上传者范围内的摘要查询，删除与撤销删除已实现，下载已支持 Range 断点续传（单/多区间由 `http.ServeContent` 处理），分片上传与断点续传已按 [ADR-0003](../../decisions/ADR-0003-分片上传与断点续传.md) 实现五个端点与流式合并。跨用户去重、多文件、版本管理、有效期、撤回、审核、归档、配额与带宽限制均未实现。秒传查询只返回元数据，复用后如何引用对象（是否新增引用计数或硬链接）尚未设计。
- 文件对象键与元数据均为服务端生成与校验，但上传与普通 API 共享 `MaxInFlight` 额度，未单独隔离上传并发与带宽；大文件长时间占用额度可能挤占其他接口。
- HTTP `MaxBytes` 为全局值，普通接口与上传共用，未按路由区分；启动校验已要求其不小于 `FileStorage.MaxUploadBytes`（示例均为 100 MiB），但上传并发与带宽仍未单独隔离。
- 进程崩溃可能残留 `<tenant>/staging/` 临时对象，已由启动即执行、之后每小时运行的 `PruneStaging` 清理（保留 1 小时）；磁盘对账每 6 小时比对一次 `files` 表与正式对象，孤儿对象在 24 小时宽限期后删除，但全量扫描会把磁盘键集合载入内存、未分批限速，大目录下的内存与耗时未验证；元数据指向缺失对象只告警，需人工恢复；staging 空目录不删除，对账与上传并发的边界仅靠 mtime 宽限期保障。
- 上传幂等在 handler 内集成：占位与内容写入非同一事务，占位成功但后续失败会保留 1 分钟处理中占位，期间同键重试返回 409；崩溃后由租约过期兜底。
- 文件存储仅通过 `t.TempDir` 单元测试覆盖往返、超限清理与非法键拒绝，未在目标机验证大文件、并发写入与磁盘满场景。
- 秒传查询成功、未命中、跨租户、跨用户、非法摘要与存储错误分支由 handler 桩与 `go-sqlmock` 覆盖，`ORDER BY created_at DESC LIMIT 1` 与索引在实际 PostgreSQL 上的执行计划未验证。
- 文件列表已改为键集游标分页并支持 `file_name` 子串过滤，避免深偏移线性扫描；但文件名字面匹配不走索引，大表下可能全表扫描，需后续加 trigram 或专用索引；游标基于 `(created_at, id)` 行值比较、`RFC3339Nano` 与 PostgreSQL 时间精度往返、中文大小写表现仅由桩与 `go-sqlmock` 覆盖，未在真实 PostgreSQL 验证。
- 逻辑删除先把 `status` 置为 `deleted` 并记录 `deleted_at`；`internal/fileretention` 在超过 `PurgeRetentionHours`（默认 168 小时、硬上限 1 年）后先删对象再物理删除元数据并写 `file.purge` 审计，但清理为进程内协程，多实例同时运行会对同一批记录重复尝试（依赖删除幂等，未做分布式锁）；清理与删除的时序、磁盘满、对象删除长期失败均未在真实环境验证，也无 `files` 表与磁盘对象的全量对账。
- 撤销删除已实现 `deleted → active` 并校验磁盘对象仍在，但若对象已被保留期清理才返回 409 `file_object_missing`，元数据仍为 `deleted` 等待到期物理删除，不做自动修复；恢复成功、幂等恢复、对象缺失、跨租户、非法标识与存储错误分支由 handler 桩与 `go-sqlmock` 覆盖，`UPDATE ... WHERE status = 'deleted'` 在真实 PostgreSQL 上的并发与锁行为未验证。保留期与清理间隔配置的非法值由启动校验拦截，但运行中修改不生效。
- 分片上传的会话与分片表迁移 `0009_upload_sessions.sql` 未在 PostgreSQL 16 执行；会话存取、行锁合并、分片冲突与过期清理仅由 `go-sqlmock` 与进程内桩验证，未验证真实并发合并、PgBouncer 事务池下的行锁与字符集。
- 分片合并会在单个请求内顺序打开全部分片读句柄并以有界缓冲串行复制，`chunk_count` 上限 1024；合并耗时与打开句柄数对文件句柄上限的压力未在大文件场景实测。
- 任务中心迁移 `0010_tasks.sql` 未在 PostgreSQL 16 执行；任务与回执 SQL、状态机行锁与分页游标仅在本机 15.17 真实验证，未验证 PgBouncer 事务池、并发压测与多实例行为，也未做真实进程端到端调用。
- 任务中心未实现延期、转派、撤回、附件、评论与批量操作；`due_at` 仅存储，没有到期扫描、逾期状态或到期提醒任务；权限只按 `/api/v1/tasks` 的 GET/POST 两类动作控制，没有细粒度角色。
- 任务列表的 `status` 过滤与 `(tenant_id, status, created_at)` 索引已在迁移中声明，但真实执行计划与大数据量下的翻页性能未测；回执一次最多返回 100 条，超过部分需后续增加分页能力。
- 事件中心迁移 `0011_event_outbox_webhook_inbox.sql` 未在 PostgreSQL 16 执行；Outbox 领取、投递、重试与 Inbox 去重仅在本机 15.17 验证，同机双 Worker 实例已验证 `FOR UPDATE SKIP LOCKED` 不重复领取；同机跨进程双 API 已补做 12 个任务的无重复通知验证，PgBouncer 事务池与跨机高并发下的行为未测；通知中心迁移 `0012_notifications.sql`、Worker 投递与通知幂等落库已在本机 15.17 通过集成测试与进程端到端验证，目标环境未验证。
- Outbox 投递 Worker 与任务通知中心已实现并在本机 15.17 通过集成测试与进程端到端验证，但尚未实现下游外部系统投递（HTTP 推送、消息队列等）、调度中心、上游系统注册表、对账或补偿任务；通知无推送通道（仅落库查询）、无批量已读、无按类别配置，保留期固定 90 天不可配；同机双 Worker 实例与同机跨进程双 API 已验证，跨机多实例、租约续期与 PgBouncer 事务池下的领取行为未验证。
- Webhook 只支持一把全局 HMAC 密钥与 `event_version=1`，未实现按租户/按提供方配置密钥、密钥轮换、重放窗口持久化与签名算法协商；nonce 仅参与签名，不单独去重。
- 事件与回调记录保留期固定 30 天、清理批量固定 500 条，未提供配置项；未实现 Webhook 入站列表查询、人工重放与管理界面。
- 事件与回调的真实进程端到端调用未执行；OpenAPI 契约中的回调接口以签名头替代 Bearer，门禁按 `signatureVerifiedRoutes` 排除幂等键要求。
- 分片 PUT 的幂等占位与最终落盘不在同一事务，占位成功后失败会保留 1 分钟处理中占位；过期清理与合并完成均为进程内协程，多实例同时运行对同一会话重复尝试依赖操作幂等，未做分布式锁。
- `GET /api/v1/files/uploads/{upload_id}` 依赖逐个 `HeadObject` 校验分片存在性，大分片数下的查询时延未测；磁盘对象被外部删除时只会清理分片记录，不修复会话整体状态。
- 登录限流默认使用 Redis 共享令牌桶，Redis 故障时降级为进程内限流；降级期间多实例不再共享计数，实际放行量可能放大，需在目标机做 Redis 故障切换压测。
- Redis 限流脚本、键 TTL、降级切换与熔断状态机仅有单元测试（脚本执行器为桩），未连接真实 Redis 验证 Lua 原子性、`TIME` 行为、熔断阈值在真实超时下的表现或 PgBouncer/Redis 同时故障场景；`Retry-After` 仍固定为 1 秒。
- 熔断为进程内单实例状态，阈值 5 次与冷却 10 秒为代码常量，未做真实 Redis 故障切换压测，也未与 `/readyz` 的 Redis 健康状态联动。
- OpenAPI 契约为手写静态契约，只校验路由、认证、幂等与错误码一致性，未执行完整 Schema 校验，也未与真实服务比对响应体。
- 并发保护为进程级固定上限，不按路由或租户隔离；已接入业务指标，但未做真实压测，`MaxInFlight` 默认值是否匹配目标机待验证。
- 并发拒绝发生在认证与幂等之前，不写审计与安全事件，仅由运行日志、访问日志与指标覆盖。
- 业务指标仅由单元测试验证自增与默认注册表可见性，未在真实服务抓取，也未配置告警阈值与仪表盘；`/metrics` 无鉴权，依赖回环监听。
- go-zero 原生 `Breaker`/`Shedding` 在 CPU 阈值或错误率触发时返回空响应体 503，早于自定义中间件，不写审计、指标与安全事件；统一错误码契约只覆盖自定义 503。
