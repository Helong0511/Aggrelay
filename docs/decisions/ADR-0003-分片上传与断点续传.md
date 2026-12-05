# ADR-0003：文件分片上传与断点续传协议

- 状态：已实现，未验证（代码与单元测试完成，迁移未在 PostgreSQL 16 执行）
- 日期：2026-11-27
- 决策人：项目负责人（用户）
- 相关记录：[ADR-0002 阶段 4 提前实施](ADR-0002-phase4-before-g3.md)、[阶段门禁](../standards/phase-gates.md)、[Go 服务骨架](../components/backend/go.md)、[阶段 5 验证报告](../reports/verification/20261127-stage-5-files-skeleton.md)

## 背景

阶段 5 要求大文件分片上传与断点续传。总规范 8.5 节要求记录 Upload ID、文件大小、分片数、分片编号、分片哈希、已上传记录与最终 SHA-256，并处理重复分片、乱序上传、并发同片、断网、服务重启、过期、取消、合并失败与磁盘不足；分片状态不能只依赖 Redis，合并文件必须流式处理。

当前实现只有整文件流式上传（`POST /api/v1/files`）、整文件下载（已支持 Range 断点续传）与秒传查询，没有上传会话概念。客户端一旦中断只能整文件重传；服务重启也无法恢复未完成上传。

本 ADR 确定协议、数据模型与边界；实现位于 `internal/upload`、`internal/api/uploads.go` 与迁移 `0009_upload_sessions.sql`，已通过本机全部门禁，未在 PostgreSQL 16 与真实磁盘环境验证。

## 决策

### 1. 采用自定义分片协议，不引入 TUS

端点位于 `/api/v1/files/uploads`，复用现有 Bearer 认证、`RequirePermission("/api/v1/files", ...)`、幂等语义、JSON 错误结构与审计通道。TUS 协议生态成熟但与现有鉴权、幂等、错误码和审计模型不一致，需额外适配层，暂不采用。

go-zero 路由为按方法独立的树，静态段优先于参数段，`/files/uploads/...` 与既有 `/files/:id`、`/files/by-hash/:sha256` 可共存；实现时需通过路由一致性门禁校验。

### 2. PostgreSQL 为分片状态权威

新增两张表（迁移编号顺延为 `0009_upload_sessions.sql`）：

- `upload_sessions`：`id`（UUID，即 Upload ID）、`tenant_id`、`uploader_user_id`、`file_name`、`size_bytes`、`chunk_size`、`chunk_count`、`expected_sha256`、`status`、`created_at`、`updated_at`、`expires_at`、`completed_file_id`（可空）。
- `upload_parts`：`upload_id`、`part_index`、`size_bytes`、`sha256`、`created_at`，主键或唯一约束为 `(upload_id, part_index)`。

Redis 仅可作为进度缓存（可选），不得作为唯一状态来源，任何时候都以 PostgreSQL 与磁盘分片交叉校验为准。

### 3. 端点与状态机

写接口统一要求 `Idempotency-Key`（满足现有契约门禁），只读查询不要求。

| 方法与路径 | 作用 | 成功响应 |
|---|---|---|
| `POST /api/v1/files/uploads` | 创建上传会话 | 201，返回 `upload_id`、`chunk_size`、`chunk_count`、`uploaded_parts` |
| `GET /api/v1/files/uploads/{upload_id}` | 查询会话与已上传分片（断点续传） | 200，返回会话状态与已上传编号列表 |
| `PUT /api/v1/files/uploads/{upload_id}/parts/{index}` | 上传单个分片，原始请求体 | 204，无响应体 |
| `POST /api/v1/files/uploads/{upload_id}/complete` | 校验并流式合并 | 201，复用 `FileUploadResponse` |
| `DELETE /api/v1/files/uploads/{upload_id}` | 取消会话并清理分片 | 204，无响应体 |

会话状态机：`uploading` → `merging` → `completed`；`uploading` → `canceled`；`uploading`/`merging` → `expired`；合并失败时 `merging` 回到 `uploading`（可重试），不可恢复的内部错误标记 `failed`。

- 非 `uploading` 状态下上传分片返回 409 `upload_state_conflict`。
- `complete` 缺少分片返回 409 `upload_incomplete`；最终 SHA-256 与声明不符返回 409 `upload_checksum_mismatch`，并删除已合并的临时对象，会话保持 `uploading`。
- 已过期会话的查询/上传/合并/取消返回 410 `upload_expired`（统一不带存在性细节，跨租户与不存在仍为 404 `upload_not_found`）。

### 4. 存储布局与流式合并

- 分片落 `FileStorage.RootDir/<tenant_id>/chunks/<upload_id>/<index>`，目录与文件名全部由服务端生成，`index` 为整数并在写入前做范围校验。
- 每个分片边写临时文件边计算 SHA-256，与 `X-Chunk-SHA256` 比对；不符返回 400 `invalid_chunk_hash` 并清理临时文件。
- 合并时按 `part_index` 顺序读取分片，写入同目录临时对象并同步累计总 SHA-256，完成后 `MoveObject` 到 `tenant_id/年月/uuid` 正式对象，再写 `files` 元数据与 `file.upload` 审计。
- 合并全程流式，单次缓冲有界（32KiB），不把整文件读入内存；磁盘峰值约为文件大小的 2 倍（分片 + 合并临时对象），正式对象落盘后删除分片目录。

### 5. 大小、数量与配置边界

- `size_bytes` 必须为正且不超过 `FileStorage.MaxUploadBytes`（默认 100MiB）；超限 413 `file_size_too_large`。
- `chunk_size` 默认 8MiB，范围 1MiB～64MiB，且不得大于 `size_bytes`；非法返回 400 `invalid_upload_request`。
- `chunk_count = ceil(size_bytes / chunk_size)`，上限 1024；所有分片实际大小必须与声明一致，仅最后一片可小于 `chunk_size`，否则 400 `upload_size_mismatch`。
- 会话过期时间默认 24 小时，配置范围 1～168 小时；由后台协程按间隔清理过期会话与分片目录，单批上限与现有清理保持一致。

### 6. 并发、重启恢复与清理边界

- 重复分片：`(upload_id, part_index)` 唯一约束 + 哈希比对，同片同哈希按幂等成功返回 204，不同哈希返回 409 `chunk_conflict`，不覆盖已有分片。
- 并发同片：依赖唯一约束的 `ON CONFLICT` 原子处理，落库失败不改变已存在分片。
- `complete` 在事务中对会话行 `SELECT ... FOR UPDATE`，串行化同一会话的合并与取消，避免重复合并。
- 服务重启后以 PostgreSQL 已上传记录为准，磁盘分片与记录交叉校验：记录存在而分片缺失的编号不返回给客户端（需补传），磁盘有而记录无的分片删除。
- 现有 staging 清理与磁盘对账必须排除 `chunks` 目录，不得把活跃会话分片当作残留；过期分片仅由会话过期清理负责。

### 7. 安全与租户隔离

- `upload_id` 为 UUID，所有查询、上传、合并、取消 SQL 强制同时携带 `tenant_id` 与 `uploader_user_id` 过滤；跨租户、跨用户与不存在统一返回 404。
- 分片编号必须为十进制非负整数且在 `[0, chunk_count)` 内；拒绝 `..`、路径分隔符与控制字符。
- 不接受客户端提供的对象键、存储路径或文件名参与路径拼接；展示文件名沿用现有 255 字节与控制字符校验。
- 幂等键校验、租户来源与现有实现一致：租户只取令牌声明，忽略请求体中的租户参数。

### 8. 幂等策略

- 创建、完成、取消使用现有幂等中间件（请求体较小，缓冲无冲突）。
- 分片上传体可能达到 64MiB，与幂等中间件 1MiB 缓冲冲突，因此在 handler 内集成同一 `idempotency.Store`：请求摘要取分片内容 SHA-256（流式计算），作用域为 `方法与路径`（路径含 `upload_id` 与 `index`），同键同内容重放首次响应，同键不同内容 409 `idempotency_key_reused`，5xx 自动释放占位。

### 9. 审计

新增动作：`file.upload.create`、`file.upload.chunk`、`file.upload.cancel`、`file.upload.expire`；合并成功沿用 `file.upload`。审计只记录 `upload_id`、分片编号、大小与数量等非内容信息，不记录令牌、密码或分片内容；审计失败不阻断主流程。

### 10. OpenAPI 与门禁

新增 5 个操作、`UploadId` 与 `PartIndex` 参数和会话/分片响应模式；所有写操作声明 `Idempotency-Key` 与 409/413，错误码必须在 Go 源码真实出现；契约版本升级为 `0.11.0`。分片上传的请求体上限与 `MaxUploadBytes` 的关系需在描述中写明：单分片不超过 `chunk_size`，总文件不超过 `MaxUploadBytes`。

## 备选方案

- **TUS 协议**：标准化程度高，但需要额外网关语义与鉴权适配，且难以复用现有幂等与审计，暂不采用。
- **分片状态仅 Redis**：实现简单但违反规范 8.5「不能只依赖 Redis」，重启或 Redis 故障会丢失进度，不采用。
- **直接追加写入正式对象**：失败会暴露不完整对象，且无法支持并发同片与校验，不采用。

## 后果

- 正面：支持断点续传、乱序与重复分片、服务重启恢复；状态可审计、可校验；合并流式，内存有界。
- 负面：新增两张表、5 个端点、后台过期清理与较多测试；磁盘峰值约为文件大小的 2 倍；分片与合并各多一次哈希计算开销。
- 风险：合并与过期清理、取消之间存在并发竞争，依赖行锁与会话状态机约束；所有 SQL 均未在 PostgreSQL 16 执行验证。

## 未决问题

- 租户级并发会话上限、全局临时空间配额与带宽隔离。
- 会话过期与客户端仍在传输的竞争处理（是否引入最后活动时间续租）。
- 合并后与秒传、对象引用计数的整合方式。
- 分片直传对象存储后端（非本地磁盘）的适配与预签名 URL 方案。

## 失效条件

实现或真实环境验证发现以下情况时需重新评估本决策：单分片大小上限与幂等缓冲策略冲突；go-zero 路由与既有 `/files/:id` 产生不可调和的匹配歧义；PostgreSQL 行锁在目标环境无法满足合并串行化要求。
