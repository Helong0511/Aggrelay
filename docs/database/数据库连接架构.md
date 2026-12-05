# PostgreSQL + PgBouncer 连接架构

更新时间：2026-11-26  
目标版本：PostgreSQL 16.16、PgBouncer 1.26.1  
状态：设计待验证，真实连接与事务池测试未执行

## 1. 拓扑和唯一连接池

```text
Go API 共享 *sql.DB (32) ─┐
                           ├─> PgBouncer transaction pool (每 database 后端最多50) ─> PostgreSQL (70)
Go Worker 共享 *sql.DB (8) ─┘                                      │
                                                        预留至少20个非业务连接
```

`database/sql` 是唯一连接池所有者。两个池在应用启动时创建、健康检查后注入，退出时有序关闭；请求中不得创建池。后续 GORM 必须通过现有 `*sql.DB` 接入，不得让 go-zero sqlx、GORM 或仓储各自隐式创建第三套池。

## 2. 连接预算

| 层级 | 参数 | 初始值 | 作用域与说明 |
|---|---|---:|---|
| Go API | MaxOpenConns / MaxIdleConns | 32 / 16 | 全服务共享，不是每 repository |
| Go Worker | MaxOpenConns / MaxIdleConns | 8 / 4 | 后台独立预算，总量纳入 40 |
| Go 两池 | ConnMaxLifetime / ConnMaxIdleTime | 1800s / 300s | 与代理 server lifetime 协调 |
| PgBouncer | pool_mode | transaction | 禁止 session 池 |
| PgBouncer | default_pool_size | 20 | 每个 user/database pair，不是全局上限 |
| PgBouncer | max_db_connections | 50 | 每个 PgBouncer database，跨 user 合计 |
| PgBouncer | max_user_connections | 50 | 每个 PgBouncer user，跨 database 合计 |
| PgBouncer | reserve_pool_size | 5 | 每个 pool 的额外连接，触发受超时控制 |
| PgBouncer | max_client_conn | 800 | 实例客户端容量，不等于后端连接 |
| PgBouncer | max_db_client_connections | 800 | 每 database 客户端与排队容量 |
| PgBouncer | max_user_client_connections | 800 | 每 user 客户端与排队容量 |
| PostgreSQL | max_connections | 70 | 包含业务、管理、迁移、备份、监控等全部连接 |

当前只规划一个应用 database mapping 和一个应用 user；新增 database、别名或 user 前必须重新计算各池和 reserve 组合。Go 40 小于 PgBouncer 50，PgBouncer 50 与 PostgreSQL 70 之间至少留 20 个非业务连接。上述不等式是预算约束，不是运行证明。

## 3. 等待与超时

- `reserve_pool_timeout=3s`，`query_wait_timeout=10s`，避免无限等待后端连接。
- `idle_transaction_timeout=30s`，清理 idle-in-transaction；`server_idle_timeout=300s`、`server_lifetime=1800s`。
- `server_connect_timeout=5s`、`server_login_retry=1s`、`client_idle_timeout=3600s`。
- 所有 SQL 使用 Context Deadline；连接获取、事务时间和重试必须有上限。
- 有限重试只允许用于明确可重试错误，采用指数退避和抖动，不得多层叠加。

应用监控 `InUse`、`Idle`、`WaitCount`、`WaitDuration`、连接获取和事务耗时；代理侧使用 `SHOW POOLS`、`SHOW STATS`、`SHOW DATABASES`、`SHOW CONFIG`；数据库侧检查活跃连接、锁等待和长事务。

## 4. transaction pooling 硬性边界

普通业务连接禁止依赖跨事务保留的 session 状态：

- Session 级 `SET`/`RESET`、`LISTEN`、session advisory lock。
- 依赖同一后端会话的临时表、跨事务游标。
- SQL `PREPARE`/`EXECUTE`/`DEALLOCATE` 生命周期。
- 假设下一事务仍使用同一个 PostgreSQL 后端连接。

租户上下文如需 RLS，必须在事务内使用经过验证的 `SET LOCAL`，事务结束自动清理，并做连接复用串租户负向测试。通知订阅使用独立专用路径，不混入普通 API 池。

`max_prepared_statements=0` 为初始值，GORM `PrepareStmt` 默认关闭。PgBouncer 1.26.1 支持跟踪协议级 named prepared statements，但不等同于支持 SQL 层 PREPARE；只有目标驱动和并发交错专项测试通过后才允许开启。

## 5. 账号与网络边界

- 应用、迁移、备份、监控、PgBouncer 管理和统计账号分离并最小授权。
- PgBouncer 管理端口仅 loopback 或受控管理网，管理/统计/应用账号不得复用。
- 模板使用 SCRAM 认证文件占位，不保存真实密码或秘密。
- PostgreSQL 与 PgBouncer 初始仅监听 127.0.0.1；公网不得直接暴露。

## 6. 必须执行的专项验证

1. 多并发事务交错、取消、断连、重连和连接耗尽。
2. `SHOW POOLS` 证明实际 user/database 池、reserve 和后端总量符合预算。
3. 临时表、session SET、LISTEN、advisory lock、SQL/协议 prepared statements 的负向或兼容测试。
4. 事务内 `SET LOCAL` 后连接复用不串租户。
5. Go 进程内代码搜索与运行时 `DB.Stats` 证明不存在未纳入预算的第二套池。
6. 备份、迁移、监控和业务同时运行时仍保留应急连接。

以上项目当前全部未执行，完整 G3 不得放行。
