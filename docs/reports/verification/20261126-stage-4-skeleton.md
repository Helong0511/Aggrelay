# 阶段 4 骨架验证报告（2026-11-26 起，2026-11-27 更新）

任务：按用户决定，在完整 G3 受阻期间开始阶段 4 Go 核心骨架。  
范围依据：[ADR-0002](../../decisions/ADR-0002-phase4-before-g3.md)、[Go 服务骨架](../../components/backend/go.md)。

## 结论

骨架已在本机真实完成格式化、编译、静态检查、单元测试与竞态检测，全部通过。认证核心（Argon2id 密码哈希、JWT 签发校验、Bearer 中间件）、租户 RBAC（Casbin v3.11.0、domain 隔离、默认拒绝）、登录闭环（用户查询、登录路由、`/me`）、登录审计、登录限流、管理员用户创建、Casbin 策略持久化、授权管理接口、权限拒绝审计、幂等 Inbox、安全事件通道（认证失败与限流拒绝）、业务指标（认证失败、限流、并发、授权拒绝、幂等）与首个管理员离线引导已完成并纳入同一套验证。另核验 go-zero 原生访问日志、panic 恢复、超时、连接上限与自适应降载默认开启，并增加配置回归断言。  
**未连接任何真实 PostgreSQL、PgBouncer 或 Redis，迁移 SQL 未在 PostgreSQL 16 执行，未执行集成、压测与目标机部署，因此不构成阶段 4 通过，也不具备部署或上线条件。**

## 环境

| 项目 | 值 |
|---|---|
| 操作系统 | Windows 11 10.0.26300 |
| Go | 1.27.4（经 `GOTOOLCHAIN=go1.27.4` 下载后使用，`go.mod` 锁定 `go 1.27.4`） |
| go-zero | v1.10.3 |
| pgx | v5.13.0 |
| go-redis | v9.24.0 |
| golang-jwt/jwt | v5.3.0 |
| golang.org/x/crypto | v0.59.0 |
| Casbin | v3.11.0 |
| google/uuid | v1.6.0 |
| go-sqlmock（仅测试） | v1.5.2 |
| prometheus/client_golang | v1.23.2（引入 JWT 与 x/crypto 时由 v1.25.0 回退，`go mod tidy` 后锁定） |
| Node.js | 24.14.0 |

## 文件变更

新增：

- `go.mod`、`go.sum`
- `Makefile`
- `cmd/aggrelay-api/main.go`
- `cmd/aggrelay-bootstrap/main.go`
- `internal/authz/validate.go`
- `internal/api/authz.go`、`authz_test.go`
- `internal/bootstrap/bootstrap.go`、`bootstrap_test.go`
- `internal/config/config.go`、`config_test.go`
- `internal/db/pool.go`、`pool_test.go`
- `internal/cache/redis.go`、`redis_test.go`
- `internal/httpx/httpx.go`、`httpx_test.go`
- `internal/httpx/concurrency.go`、`concurrency_test.go`
- `internal/auth/password.go`、`password_test.go`
- `internal/auth/jwt.go`、`jwt_test.go`
- `internal/auth/middleware.go`、`middleware_test.go`
- `internal/authz/model.conf`
- `internal/authz/authz.go`、`authz_test.go`
- `internal/authz/adapter.go`、`adapter_test.go`
- `internal/authz/middleware.go`、`middleware_test.go`
- `internal/user/store.go`、`store_test.go`
- `internal/audit/recorder.go`、`recorder_test.go`、`security.go`、`security_test.go`
- `internal/idempotency/store.go`、`middleware.go`、`store_test.go`、`middleware_test.go`
- `internal/metrics/metrics.go`、`metrics_test.go`
- `internal/ratelimit/limiter.go`、`limiter_test.go`、`middleware.go`、`middleware_test.go`、`redis_limiter.go`、`redis_limiter_test.go`、`breaker.go`、`breaker_test.go`
- `internal/api/response.go`、`login.go`、`login_test.go`、`me.go`、`me_test.go`、`users.go`、`users_test.go`
- `internal/app/app.go`、`app_test.go`、`preflight_test.go`
- `deploy/migrations/0001_users.sql`、`0002_audit_logs.sql`、`0003_casbin_rule.sql`、`0004_idempotency_keys.sql`、`0005_security_events.sql`
- `configs/aggrelay-api.yaml.example`
- `docs/api/openapi.json`
- `tests/gates/openapi.test.mjs`
- `docs/components/backend/go.md`
- `docs/decisions/ADR-0002-phase4-before-g3.md`

修改：

- `internal/config/config.go`、`config_test.go`：新增仅加载数据库配置的 `LoadDatabase`，供离线引导命令使用。
- `internal/metrics` 新增后，`internal/auth/middleware.go`、`internal/ratelimit/middleware.go`、`internal/httpx/concurrency.go`、`internal/authz/middleware.go`、`internal/idempotency/middleware.go`：在认证失败、限流拒绝/判定失败、并发拒绝、授权拒绝、幂等重放/冲突分支同步自增业务指标。
- `internal/config/config_test.go`：新增原生中间件默认开启的回归断言（Log/Recover/Prometheus/Timeout/MaxConns/MaxBytes 与 CpuThreshold）。
- `docs/api/openapi.json`：`ServiceUnavailable` 描述补充原生降载/熔断可能返回空响应体 503 的边界。
- `internal/user/store.go`：导出 `NormalizeUsername`，统一用户名归一化规则。
- `internal/api/users.go`、`users_test.go`：复用 `user.NormalizeUsername`。
- `internal/audit/recorder.go`：新增授权变更动作与 `authz` 资源常量，以及幂等冲突动作与 `idempotency` 资源常量。
- `internal/cache/redis.go`：新增 `EvalInt`，为限流提供原子 Lua 脚本执行入口。
- `internal/ratelimit/limiter.go`、`middleware.go`：抽出 `Allowance` 接口，进程内限流补充 `AllowContext`，中间件在判定失败时返回 503；后续新增 `MiddlewareWithEvents`，限流拒绝时写安全事件。
- `internal/ratelimit/redis_limiter.go`：新增进程内熔断，Redis 连续失败 5 次后打开、冷却 10 秒，冷却结束单探测，成功恢复、失败重新熔断；熔断期间直接走进程内降级，不访问 Redis。
- `internal/auth/middleware.go`、`middleware_test.go`：新增 `RequireAuthWithEvents`，认证失败时写安全事件；原 `RequireAuth` 委托给它并保持不写事件。
- `internal/httpx/httpx.go`：新增 `RemoteIP`，安全事件只记录直连地址。
- `internal/config/config.go`、`config_test.go`：`AppConf` 新增 `MaxInFlight`（默认 64），校验范围 1～`MaxConns`，并补充非法值拒绝测试。
- `configs/aggrelay-api.yaml.example`：`App` 段新增 `MaxInFlight: 64` 与说明。
- `internal/app/app.go`：新增 `httpx.LimitConcurrency`，包裹登录、当前身份、用户创建与四个授权变更路由；健康检查与指标不包裹。
- `docs/api/openapi.json`：所有 `/api/v1` 接口声明 503 `ServiceUnavailable`，`x-error-codes` 增加 `server_busy`，组件由 `RateLimiterUnavailable` 改为 `ServiceUnavailable`。
- `internal/app/app.go`：注册授权管理路由，为五个写接口叠加幂等中间件，登录限流改为 Redis 共享实现，启动并停止过期幂等记录与过期安全事件清理协程；认证中间件与限流中间件接入安全事件记录器。
- `internal/app/app.go`：`Run` 启动前通过 `probeListenAddr` 预检监听地址，端口被占用时返回可读错误而非让 go-zero `handleError` panic 退出；`preflight_test.go` 覆盖空闲、占用与 `Run` 三个场景。
- `docs/standards/phase-gates.md`：G4 段引用 ADR-0002 的豁免与限制。
- `README.md`、`docs/README.md`：状态、命令与索引。
- `tests/gates/docs.test.mjs`：UTF-8 扫描范围加入 Go 源码目录，必需文档加入本报告。
- `docs/components/backend/go.md`、`docs/standards/phase-gates.md`、`README.md`：补充业务指标说明与状态。

## 真实命令与结果

```powershell
gofmt -w ./internal ./cmd
go build ./...
go vet ./...
go test ./...
go test -race ./...
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs
```

| 命令 | 结果 |
|---|---|
| `go build ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test ./...` | 16 个包通过（14 个含测试、2 个入口包无测试） |
| `go test -race ./...` | 16 个包通过（14 个含测试、2 个入口包无测试） |
| `node --test ...` | 21 项通过（原有 15 项 + OpenAPI 契约 6 项） |

测试覆盖的关键断言：

- 回环监听强制、连接/并发上限超出预算时拒绝启动。
- DSN 密码转义、`default_query_exec_mode=exec`、超时参数。
- 密码只从环境变量读取，缺失时加载失败。
- 连接池参数确实应用到 `*sql.DB`。
- Redis 客户端超时、池大小与重试次数。
- `/readyz` 必需依赖失败返回 503，可选依赖失败降级为 200。
- 请求 ID 合法值复用、非法值替换、安全响应头。
- 关闭顺序固定为 HTTP → 缓存 → 数据库，且单步失败不跳过后续步骤。
- Argon2id 哈希可往返校验，盐随机，非法 PHC 格式与超大参数被拒绝，超长密码返回错误。
- JWT 过期、错误 issuer/audience、篡改签名、HS512 算法、缺失租户声明均被拒绝；密钥不足 32 字节或 TTL 越界时拒绝构造签发器。
- 认证中间件对缺失、非 Bearer、空令牌与校验失败统一返回 401，合法令牌注入租户与用户声明。
- RBAC 默认拒绝，授予角色与权限后放行；同名角色在另一租户不继承策略；`keyMatch2` 路径参数与动作隔离生效。
- 撤权后立即拒绝；空租户/用户/角色/对象/动作返回明确错误；并发绑定与判定无数据竞争。
- 登录成功返回令牌且禁止缓存；错误密码、用户不存在、非 active 均返回同一 401 消息。
- 登录参数校验拒绝非法 UUID、空用户名、空密码、超长密码与超过 4096 字节的请求体，且不查询用户。
- 用户查询 SQL 强制 `tenant_id` 与 `deleted_at IS NULL`；数据库错误与签发失败返回 500。
- 登录成功与凭据失败各写入 1 条审计，失败审计不记录用户标识；审计写入失败不改变登录响应。
- 审计事件拒绝空租户、空动作、非法结果与非法 UUID；User-Agent 与请求 ID 按字符截断，不破坏 UTF-8。
- 限流在突发额度耗尽后拒绝、按时间回填、回填不超过突发上限、不同 key 互不影响；key 达到上限时拒绝新 key，满桶回收后恢复。
- 限流超限返回 429、`Retry-After: 1` 与 `no-store`，且不进入后续处理器；非法速率、突发或 key 上限拒绝构造限流器。
- 客户端地址仅在直连为回环时信任合法 `X-Real-IP`，非法转发头回退到直连地址，非回环直连忽略转发头。
- 配置校验拒绝非正速率、零突发与超过 100000 的 key 上限。
- 管理员创建用户从令牌声明取租户，用户名去空白并转小写，写入 Argon2id 哈希且可校验；响应 201 且禁止缓存。
- 用户名重复映射为 409 `username_exists` 并写失败审计；非法 JSON、非法用户名、过短密码与超大请求体返回 400 且不写库。
- 创建用户存储错误返回 500；未认证返回 401；审计失败不改变 201 响应。
- Casbin 策略持久化：启动时从 `casbin_rule` 加载并可正确授权，空表保持默认拒绝，加载失败返回错误。
- 授予权限/绑定角色触发增量 INSERT 且参数按固定列补齐；撤权按精确条件 DELETE。
- 持久化失败返回错误且内存策略不生效；全量保存使用事务，失败回滚；按条件删除生成正确 WHERE；超过列数的策略被拒绝。
- 授权管理四类变更成功返回 204 且禁止缓存，租户只取令牌声明，成功写审计；非法 JSON、非 UUID 用户、非法角色/对象/动作返回 400 且不触达授权器。
- 权限中间件拒绝时写 `authz.deny` 失败审计，包含对象与动作、租户、用户；审计失败仍返回 403，已授权请求不写拒绝审计。
- 授权持久化失败返回 500 并写失败审计；未认证返回 401；审计失败不改变 204 响应。
- 首个管理员引导：用户不存在时创建 active 用户且密码哈希可校验，绑定默认角色并授予内置最小权限集；复用 active 用户不重置密码，拒绝非 active 用户。
- 引导命令拒绝非法租户/用户名/角色/权限、创建时的弱密码，并正确传播查询、创建与授权失败；非法输入不访问存储。
- 限流模块原有断言继续通过；Redis 共享限流新增断言覆盖脚本下发、键前缀、速率/突发/TTL 参数、0/1 判定、Redis 故障降级到进程内突发额度并持续尝试 Redis、空 key 不访问 Redis、非法构造参数与 TTL 计算，以及判定失败返回 503。
- Redis 熔断：连续失败达到阈值后打开、冷却期内拒绝访问 Redis、冷却结束只放行一个探测、探测进行中拒绝并发探测、探测成功恢复、探测失败立即重新熔断，以及熔断期间不访问 Redis 且仍返回降级判定。
- 幂等 Inbox：新键原子占位且不返回既有记录；已完成记录按首次状态码、响应体与 Content-Type 重放并标记 `Idempotency-Replayed`；同键不同请求摘要返回 409 `idempotency_key_reused` 并写失败审计；处理中返回 409 `idempotency_in_progress` 与 `Retry-After: 1`。
- 幂等 Inbox：5xx 释放占位以允许重试，2xx/4xx 写回完成记录；占位失败快速失败不执行下游；写回失败不改变业务响应且不立即释放；缺少/非法幂等键 400、缺少认证 401、超过 1 MiB 请求体 413；过期记录可被重新占位，租约持续竞争返回 `ErrLeaseLost`，清理按批量上限删除并支持启动即清理。
- 安全事件：认证失败写 `auth.failure`，原因为 `missing_bearer` 或 `invalid_token`，事件不带租户与用户；合法令牌不写事件；记录器失败仍返回 401 且不影响响应。
- 安全事件：限流拒绝写 `ratelimit.reject`（原因 `rate_limit_exceeded`，含方法、路径、客户端地址与 User-Agent）；限流判定自身失败（503）不写事件；记录器失败仍返回 429。
- 安全事件存储：拒绝未知事件类型、非法事件/租户/用户标识；User-Agent 与请求 ID 按字符截断；数据库错误向上返回；批量清理按上限参数执行，启动时立即清理一次。
- 并发保护：满额时立即返回 503 `server_busy` 且不阻塞，`Retry-After: 1` 与 `Cache-Control: no-store`；额度释放后可再次进入；处理器 panic 仍释放额度；并发峰值不超过上限。
- 业务指标：各计数器调用后按预期自增；默认注册表采集时 `aggrelay_auth_failures_total`（按 `reason` 分组）、`aggrelay_ratelimit_rejections_total`、`aggrelay_ratelimit_unavailable_total`、`aggrelay_concurrency_rejections_total`、`aggrelay_authz_denials_total`、`aggrelay_idempotency_replays_total`、`aggrelay_idempotency_conflicts_total` 全部可见。
- 原生中间件：示例配置加载后 Log、Recover、Prometheus、Timeout、MaxConns、MaxBytes 均为 true，CpuThreshold 大于 0，确保访问日志与 panic 恢复未被误关闭。
- API 契约：OpenAPI 路由与 `internal/app/app.go` 注册路由完全一致；受保护接口声明 `bearerAuth`；写接口要求 `Idempotency-Key` 且声明 409/413；文档内 `$ref` 均可解析；每个响应都有描述；所有 `x-error-codes` 均在 Go 源码中真实使用；服务器地址为回环。

## 未执行项

- 真实 PostgreSQL/PgBouncer/Redis 连接与事务池兼容测试。
- Linux 信号处理、systemd 托管、端口与 cgroup 行为。
- 依赖漏洞扫描、性能压测、故障注入、备份恢复。
- 认证、JWT、RBAC、登录闭环、审计、限流、用户创建、策略持久化、授权管理、幂等 Inbox、安全事件通道与首个管理员引导仅有单元测试；事件与文件中心尚未实现。读取类操作审计按规范不纳入逐条记录，由访问日志覆盖。
- OpenAPI 契约为手写静态契约，未执行完整 Schema 校验、未与真实服务比对请求/响应，也未由契约生成客户端或服务端代码。
- 并发保护仅有单元测试，未做真实压测，`MaxInFlight` 默认值与「满额立即拒绝还是短时排队」的实际效果未在目标机验证。
- 业务指标仅有单元测试，未在真实服务抓取 `/metrics`，未配置告警阈值、仪表盘或指标保留策略。
- 登录限流默认使用 Redis 共享令牌桶，故障时降级为进程内限流；多实例共享、Lua 原子性、熔断切换与降级恢复未连接真实 Redis 验证，降级期间保护强度相当于单实例。
- 迁移 SQL（用户表、审计表、Casbin 策略表、幂等表、安全事件表）未在 PostgreSQL 16 执行，本机 PostgreSQL 15.17 按要求未连接；幂等并发与 `ON CONFLICT` 真实行为未压测。
- GitHub Actions 实际运行。

## 剩余风险

- 骨架未经真实依赖验证，连接复用与 PgBouncer `transaction` 池行为仍是设计推断。
- `Run` 启动前已预检监听地址，端口占用返回可读错误而非 panic；探测与正式启动之间仍有极小竞争窗口，窗口内地址被抢占时 go-zero 仍会 panic，预检只消除最常见的占用误用。
- `rest` 自动设置的 `ReadTimeout`/`WriteTimeout` 为请求超时的 0.8/1.1 倍，而 `ReadHeaderTimeout`、`IdleTimeout` 由应用显式覆盖，实际组合需在目标机确认。
- 指标已注册认证失败、限流拒绝/判定失败、并发拒绝、授权拒绝与幂等重放/冲突计数器，但仍未配置告警阈值、仪表盘与真实抓取；`/metrics` 无鉴权，依赖回环监听约束访问边界。
- 并发保护为进程级固定上限，不按路由或租户隔离，拒绝不写审计与安全事件，仅计入指标；需结合目标机压测调整上限。
- RBAC 策略已持久化到 `casbin_rule` 表并在启动时加载，授权管理接口与离线引导已补齐，但缺少多实例变更通知与缓存失效，多实例并发变更需人工协调。
- 用户存储、审计与策略持久化仅由 `go-sqlmock` 验证，未验证 pgx 驱动、PgBouncer 事务池与 UTF-8 字符集的真实行为。
- 用户名统一小写与 ASCII 字符集已在写入侧强制，中文等非 ASCII 用户名暂不支持，需业务确认；用户创建与管理员引导均不校验租户存在性（尚无租户表）。
- 未执行迁移且未运行引导命令时，`POST /api/v1/users` 与授权管理端点固定返回 403；引导命令与授权管理接口未在真实 PostgreSQL 上执行。
- 审计为同步写入，授权变更与权限拒绝已接入 `audit_logs`，认证失败与限流拒绝已接入独立安全事件通道；读取类操作不逐条审计。安全事件表迁移未在 PostgreSQL 16 执行，90 天保留期清理与高并发写放大未验证。
- 登录限流在 Redis 可用时多实例共享计数；Redis 故障降级后按实例放行，实际放宽为实例数倍数，地址轮换攻击下 key 上限仍可能连带拒绝新地址；熔断阈值与冷却为固定常量，需在目标机压测 Redis 故障切换。
- 幂等记录以数据库唯一约束保证正确性，但处理中依赖 1 分钟租约，未实现等待首个请求完成的同步语义；写回失败时存在业务已成功但无法重放的窗口。
- 幂等仅覆盖五个写接口，未接入 Webhook Inbox、事件消费去重与任务业务键；过期清理由进程内协程执行，多实例并发清理开销未验证。
- go-zero 原生 `Breaker`/`Shedding` 触发时返回空响应体 503，早于自定义中间件，不带错误码与 `Retry-After`，也不写审计、指标或安全事件；与统一错误契约存在边界差异。

## 资源变化

- 新增 `internal/metrics` 仅为进程内计数器，启动内存增量可忽略；未新增常驻 goroutine、连接池、端口或后台循环。
- `/metrics` 继续复用既有 HTTP 端口；业务指标与 go-zero 默认 HTTP 指标共用默认注册表。
- 访问日志、panic 恢复、超时、请求体上限、连接上限与自适应降载均为 go-zero 既有能力，本次只做核验与配置回归断言，未增加运行开销。

## 风险等级

中：骨架与安全能力仅有本机单元测试和静态门禁，未连接真实 PostgreSQL/PgBouncer/Redis，未做目标机压测与部署验收，状态维持「未验证可部署」。业务指标为纯进程内计数，风险低；原生降载/熔断返回空体 503 与统一错误契约存在边界差异。

## 下一阶段计划

1. 待目标环境可用后，执行 PostgreSQL 16、PgBouncer transaction 池与 Redis 的真实迁移、登录、幂等、限流与安全事件集成测试。
2. 完成 G3 的 Ubuntu 24.04 原生基础设施验证（systemd、Nginx、PgBouncer、Redis、cgroup、端口与资源上限）。
3. G3 通过后再进入阶段 5「文件和上传下达中心」；在此之前不启动文件与事件模块。
