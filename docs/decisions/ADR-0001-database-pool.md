# ADR-0001：database/sql 唯一拥有业务连接池

日期：2026-11-26  
状态：已接受（设计决策，运行验证未完成）  
复查日期：阶段 3 事务池专项测试完成后

## 背景

总规范要求 Go → PgBouncer transaction pool → PostgreSQL，同时后续可能使用 go-zero 和 GORM。若 sqlx、GORM 和仓储分别建池，会使 MaxOpenConns、连接等待和 PostgreSQL 总预算失效。

## 决策

1. 由应用基础设施层统一创建并管理两个共享 `*sql.DB`：API 32 连接、Worker 8 连接。
2. GORM 在技术可行且驱动兼容时复用现有 `*sql.DB`；禁止再调用会独立建池的初始化路径。
3. go-zero 的 HTTP/RPC 能力与数据访问解耦，不引入另一套 sqlx 业务连接池。
4. 两池均设置 MaxOpenConns、MaxIdleConns、ConnMaxLifetime、ConnMaxIdleTime，启动时健康检查，退出时最后关闭。
5. 所有数据库访问必须有 Context Deadline，暴露 DB.Stats 和连接获取/事务指标。
6. PgBouncer 使用 transaction 模式，初始 `max_prepared_statements=0`，GORM PrepareStmt 默认关闭。

## 替代方案

- **仅使用 go-zero sqlx**：可减少一层 ORM，但与既定 GORM 评估目标不一致；可在后续证明 GORM 无明确收益时重新评估。
- **仅使用 GORM 独立连接池**：实现直接，但无法同时保证多个入口的全局连接预算，因此拒绝。
- **session pooling**：会话状态简单，但不符合规范且连接扩展性较差，因此拒绝。

## 影响

- 数据访问必须显式依赖注入，不允许 repository 自行连接数据库。
- 事务内才能使用 `SET LOCAL`；session 状态功能需要专用设计。
- 连接池测试必须同时覆盖 API/Worker 并发和 PgBouncer 复用。
- 若未来增加池、database mapping 或 user，必须同步修改预算、ADR、配置和测试。

## 验证条件

在真实 PostgreSQL 16.16 + PgBouncer 1.26.1 上证明：连接数不超预算、无第三套池、事务取消/断连可恢复、连接复用不泄漏 session 或 tenant 状态。当前未执行。
