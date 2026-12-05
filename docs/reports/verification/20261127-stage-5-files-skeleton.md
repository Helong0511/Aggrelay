# 阶段 5 文件中心最小骨架验证报告（2026-11-27）

任务：在 G3 仍受阻期间按 ADR-0002 同一豁免原则，实现「阶段 5：文件和上传下达中心」的最小骨架。  
范围依据：[ADR-0002](../../decisions/ADR-0002-phase4-before-g3.md)、[Go 服务骨架](../../components/backend/go.md)、[阶段门禁](../../standards/phase-gates.md)。

## 结论

文件中心最小骨架已在本机真实完成格式化、编译、静态检查、单元测试与竞态检测，全部通过。新增本地磁盘对象存储（流式写入 + SHA-256 + 原子落盘 + 键校验）、文件元数据存储（租户隔离 SQL）、流式上传（`http.MaxBytesReader` 限幅、边落盘边算哈希、上传幂等在 handler 内复用 Inbox Store）、租户隔离下载（RFC 5987 文件名编码、下载审计）、同租户同上传者范围的秒传查询（按内容摘要查元数据）、租户隔离分页列表、逻辑删除、到期物理清理、staging 残留清理、文件恢复、下载 Range 断点续传，以及按 ADR-0003 实现的分片上传与断点续传（`upload_sessions`/`upload_parts`、5 个端点、流式合并、过期清理）与迁移 `0006_files.sql` 至 `0009_upload_sessions.sql`。OpenAPI 契约同步覆盖文件与分片上传接口，静态门禁幂等要求收紧到写方法。  
**未连接任何真实 PostgreSQL、PgBouncer 或 Redis，`files` 与 `upload_sessions`/`upload_parts` 迁移未在 PostgreSQL 16 执行，未做真实磁盘大文件、分片并发合并与磁盘满验证，因此不构成阶段 5 通过，也不具备部署或上线条件；骨架标记为「未验证可部署」。**

## 环境

与阶段 4 报告一致：Windows 11 10.0.26300；Go 1.27.4（`go.mod` 锁定）；go-zero v1.10.3；pgx v5.13.0；go-sqlmock v1.5.2（仅测试）；google/uuid v1.6.0；Node.js 24.14.0。本轮未新增第三方依赖。

## 文件变更

新增：

- `deploy/migrations/0006_files.sql`：`files` 表（对象键唯一、状态/长度检查约束）与 `(tenant_id, created_at DESC)` 索引。提示词原定编号 `0005` 已被安全事件表占用，顺延为 `0006`。
- `deploy/migrations/0007_files_soft_delete.sql`：将 `files_status_check` 由仅 `active` 放开为 `active`/`deleted`，支持逻辑删除；未在 PostgreSQL 16 执行。
- `deploy/migrations/0008_files_deleted_at.sql`：新增 `deleted_at` 列，回填历史逻辑删除记录，并建立仅覆盖 `status='deleted'` 的 `deleted_at` 部分索引，供到期物理清理使用；未在 PostgreSQL 16 执行。
- `internal/fileretention/retention.go`、`retention_test.go`：保留期物理清理协程，先删磁盘对象再物理删除元数据，失败保留元数据待下轮重试，成功写 `file.purge` 审计。
- `internal/storage/storage.go`、`storage_test.go`：`Storage` 接口（Put/Get/Delete/Head 四方法）与 `LocalStorage`（另含 `MoveObject`、`PruneStaging`），键校验、同目录临时文件、超限清理、目录逃逸防御、staging 残留清理。
- `internal/filemeta/filemeta.go`、`filemeta_test.go`：`FileMeta` 与 `PostgresStore`，插入校验、租户隔离查询、唯一冲突映射。
- `internal/api/files.go`、`files_test.go`：上传/下载处理器与进程内桩（幂等 Store、元数据 Store）测试。
- `docs/reports/verification/20261127-stage-5-files-skeleton.md`：本报告。

修改：

- `internal/audit/recorder.go`：新增 `ActionFileUpload`、`ActionFileDownload`、`ActionFileDelete`、`ActionFilePurge` 动作与 `ResourceFile` 资源常量。
- `internal/config/config.go`：新增 `FileStorageConf`（`RootDir` 默认 `./data/files` 非空校验；`MaxUploadBytes` 默认 104857600、范围 1～1 GiB；`PurgeRetentionHours` 默认 168、范围 1～8760；`PurgeIntervalMinutes` 默认 60、范围 1～1440）、`NormalizedRootDir()`、`PurgeRetention()` 与 `PurgeInterval()`，纳入 `Config.Validate`；新增交叉校验，要求 HTTP `MaxBytes` 不小于 `MaxUploadBytes`，避免原生中间件先于处理器拒绝大文件。
- `internal/config/config_test.go`：合法配置补齐 `FileStorage` 段，新增空根目录、上传上限越界、保留期与清理间隔越界拒绝、根目录规范化与时长换算测试，示例配置模板补段；新增 `MaxBytes` 小于上传上限拒绝、等于时通过的交叉校验测试，并将合法配置与模板的 `MaxBytes` 调整为 100 MiB。
- `internal/idempotency/middleware.go`：导出 `ValidKey`，供流式上传复用键长度与字符集校验（不引入幂等中间件）。
- `internal/app/app.go`：组装 `storage.LocalStorage`、`filemeta.PostgresStore` 与 `api.NewFileHandler`，注册 `POST /api/v1/files`、`GET /api/v1/files`、`GET /api/v1/files/:id`、`GET /api/v1/files/by-hash/:sha256` 与 `DELETE /api/v1/files/:id` 五条路由（`limitAPI` → `RequireAuthWithEvents` → `RequirePermission`，写接口再叠加幂等中间件）；在清理上下文中启动 `fileretention.Run`，与幂等、安全事件清理共用取消信号；既有关闭逻辑不变，LocalStorage 无需关闭。
- `configs/aggrelay-api.yaml.example`：新增 `FileStorage` 段与说明（含保留期与清理间隔），`MaxBytes` 调整为 104857600。
- `docs/api/openapi.json`：版本 0.5.0，新增文件标签、`POST /api/v1/files` 与 `GET /api/v1/files/{id}` 操作、`FileId` 参数、`FileUploadResponse` 模式与 `NotFound` 响应组件，`PayloadTooLarge` 描述区分两类 413。
- `tests/gates/openapi.test.mjs`：路由一致性测试将 go-zero `:id` 归一化为契约 `{id}` 后比较；幂等要求限定 `POST/PUT/PATCH/DELETE`（登录与 `/me` 仍排除），GET 下载只要求 Bearer 认证；测试总数保持 6 项。
- `tests/gates/docs.test.mjs`：必需文档清单加入本报告。
- `docs/components/backend/go.md`：新增「文件中心（最小骨架）」小节，目录树补 `internal/storage`、`internal/filemeta`，能力表与已知限制同步。
- `docs/standards/phase-gates.md`、`README.md`：追加阶段 5 状态与「未验证可部署」表述。

### 本轮增量：同上传者秒传、文件列表与逻辑删除

- `internal/filemeta/filemeta.go`、`filemeta_test.go`：新增 `GetByTenantUploaderAndHash`（`tenant_id` + `uploader_user_id` + `sha256` + `status = 'active'`，`ORDER BY created_at DESC LIMIT 1`）与 `NormalizeSHA256`（去空白、转小写、64 位十六进制校验）；补 sqlmock 成功、归一化、未命中、非法参数与 SQL 过滤静态断言。
- `internal/api/files.go`、`files_test.go`：`fileMetaStore` 接口增加按摘要查询；新增 `LookupByHash`（非法摘要 400 `invalid_file_hash`、未命中 404 `file_hash_not_found`、成功 200 复用 `FileUploadResponse` 并 `Cache-Control: no-store`）；桩实现新方法，覆盖成功、大写摘要归一化、非法摘要、跨租户、跨用户、未命中与存储错误，并断言不写审计。
- `internal/app/app.go`：注册 `GET /api/v1/files/by-hash/:sha256`，与下载同构保护（`limitAPI` → `RequireAuthWithEvents` → `RequirePermission("/api/v1/files", GET)`），置于 `GET /api/v1/files/:id` 之前。
- `internal/filemeta/filemeta.go`、`filemeta_test.go`：新增 `ListByTenant`（`tenant_id` + `status = 'active'`，`ORDER BY created_at DESC, id DESC LIMIT/OFFSET`）与 `MaxListLimit=100`；补 sqlmock 成功、空结果、非法参数、查询错误与 SQL 过滤静态断言。
- `internal/api/files.go`、`files_test.go`：新增 `List`（`limit` 默认 50、1～100，`offset` 非负，非法 400 `invalid_request`，成功 200 `FileListResponse` 且 `Cache-Control: no-store`）；桩实现分页、过滤与排序，覆盖默认分页、指定分页、空数组、非法参数与存储错误，并断言不写审计。
- `internal/app/app.go`：注册 `GET /api/v1/files`（`RequirePermission("/api/v1/files", GET)`），与上传共用同路径不同方法。
- `internal/filemeta/filemeta.go`、`filemeta_test.go`：新增 `StatusDeleted`、`MarkDeleted`（`UPDATE ... SET status='deleted' WHERE tenant_id AND id AND status='active'`，影响行数 0 返回 `ErrNotFound`）；补 sqlmock 成功、未命中、非法参数、数据库错误与 SQL 过滤静态断言。
- `internal/api/files.go`、`files_test.go`：新增 `Delete`（查元数据取对象键 → 逻辑删除 → 独立超时尽力清理对象 → 写 `file.delete` 审计 → 204 无响应体）；覆盖成功、重复删除、跨租户、不存在、已删除状态、非法 UUID 与存储错误，且断言失败路径不改变元数据、不清理对象。
- `internal/app/app.go`：注册 `DELETE /api/v1/files/:id`，保护链为 `limitAPI` → `RequireAuthWithEvents` → `RequirePermission("/api/v1/files", DELETE)` → `idempotencyMiddleware.Wrap`。
- `docs/api/openapi.json`：版本 0.6.0，新增秒传查询路径、`FileSHA256` 参数与 200/400/401/403/404/500/503 响应及错误码；修正上传上限描述为「由 `MaxUploadBytes` 决定，启动校验要求 HTTP `MaxBytes` 不小于该值」。

### 本轮增量：文件保留期物理清理

- `internal/filemeta/filemeta.go`、`filemeta_test.go`：`MarkDeleted` 改为同时写入 `deleted_at = now()`；新增 `PurgedFile`、`ListPurgeCandidates`（`status='deleted' AND deleted_at < cutoff ORDER BY deleted_at ASC LIMIT`，`cutoff` 为空或批量越界返回 `ErrInvalidArgument`）与 `DeletePurged`（`DELETE ... WHERE tenant_id AND id AND status='deleted'`，影响行数为 0 返回 `ErrNotFound`）；补 sqlmock 成功、未命中、非法参数、数据库错误与 SQL 过滤静态断言。
- `internal/fileretention/retention.go`、`retention_test.go`：新增清理协程。`PurgeOnce` 单轮最多 10 批，逐条先删对象再物理删除元数据：对象删除失败（非 `storage.ErrNotFound`）跳过并保留下轮重试，元数据已消失不计数，成功写 `file.purge` 审计；`Run` 启动先跑一轮，按间隔执行，上下文取消即退出。
- `internal/audit/recorder.go`：新增 `ActionFilePurge = "file.purge"`。
- `internal/config/config.go`、`config_test.go`、`configs/aggrelay-api.yaml.example`：新增 `PurgeRetentionHours`（默认 168，范围 1～8760）与 `PurgeIntervalMinutes`（默认 60，范围 1～1440）及 `PurgeRetention()`/`PurgeInterval()`；补越界拒绝与时长换算测试。
- `internal/app/app.go`：在清理上下文中启动 `fileretention.Run(cleanupCtx, fileMetaStore, fileStorage, recorder, cfg.FileStorage.PurgeInterval(), cfg.FileStorage.PurgeRetention(), filemeta.DefaultPurgeBatch)`。

### 本轮增量：staging 残留清理

- `internal/storage/storage.go`、`storage_test.go`：新增 `PruneStaging(ctx, olderThan)`，只遍历 `root/<tenant>/staging` 三级固定结构，删除修改时间早于截止时间的普通文件，跳过目录与符号链接，绝不触碰正式对象；单个文件删除失败不中断其余清理，错误合并返回；补只删过期 staging、保留未过期与正式对象、空截止时间拒绝、上下文取消与空根目录测试。
- `internal/fileretention/retention.go`、`retention_test.go`：新增 `StagingPruner` 接口与 `RunStagingCleanup`（启动先跑一轮、之后每小时执行，staging 保留期 1 小时，参数非正数回落默认）；补取消前先执行一轮与空清理器直接返回测试。
- `internal/app/app.go`：在清理上下文中启动 `fileretention.RunStagingCleanup`，进程崩溃遗留的临时对象由启动首轮兜底。

### 本轮增量：files 表与磁盘对象对账

- `internal/storage/storage.go`、`storage_test.go`：新增 `WalkObjects(ctx, fn)`，只遍历 `root/<tenant>/<年月>` 三级正式对象，跳过 staging 目录、点开头临时文件、目录与符号链接，回调携带修改时间；补只遍历正式对象、上下文取消与空回调拒绝测试。
- `internal/filemeta/filemeta.go`、`filemeta_test.go`：新增 `ListObjectKeys`（按 `object_key` keyset 分页，单批 1～1000）与 `ExistsObjectKey`（存在性复核）；补分页、非法批量、SQL 过滤、存在/不存在与空键测试。
- `internal/fileretention/reconcile.go`、`reconcile_test.go`：新增 `ReconcileOnce` 与 `RunReconcile`（默认每 6 小时、孤儿宽限期 24 小时）。先扫描磁盘再按 keyset 比对元数据：过期孤儿删除前用 `ExistsObjectKey` 复核，成功后写 `file.purge`（原因 `reconciled_orphan:`）；元数据有而磁盘无只计数告警，不自动删元数据；遍历失败直接返回、不查询元数据。
- `internal/app/app.go`：在清理上下文中启动 `fileretention.RunReconcile`。

### 本轮增量：撤销逻辑删除

- `internal/audit/recorder.go`：新增 `ActionFileRestore = "file.restore"`。
- `internal/filemeta/filemeta.go`、`filemeta_test.go`：新增 `restoreQuery`（`UPDATE ... SET status='active', deleted_at=NULL WHERE tenant_id AND id AND status='deleted'`）与 `Restore`（影响行数 0 返回 `ErrNotFound`）；补 sqlmock 成功、未命中、非法参数、数据库错误与 SQL 过滤静态断言。
- `internal/api/files.go`、`files_test.go`：新增 `Restore` 处理器。先查元数据判状态：已 active 幂等返回 204 且不重复写审计；非 deleted 返回 404；deleted 时用 `HeadObject` 确认磁盘对象仍在，缺失返回 409 `file_object_missing`，存在则 `Restore` 并写 `file.restore` 审计、返回 204；不存在/跨租户/非法 UUID 统一 404 `file_not_found`；存储错误 500。`fileObjects` 接口补 `HeadObject`，桩补 `Restore` 并覆盖成功、幂等恢复、对象缺失、跨租户、不存在、非法 UUID 与存储错误。
- `internal/app/app.go`：注册 `POST /api/v1/files/:id/restore`，保护链为 `limitAPI` → `RequireAuthWithEvents` → `RequirePermission("/api/v1/files", POST)` → `idempotencyMiddleware.Wrap`；`internal/app` 路由注册与 `GET /api/v1/files/:id`（不同方法树）及静态段路由不冲突。
- `docs/api/openapi.json`：版本 0.9.0，新增 `POST /api/v1/files/{id}/restore` 操作（`FileId` + `IdempotencyKey`，204/400/401/403/404/409/413/500/503，错误码含 `file_object_missing`）。

### 本轮增量：下载 Range 断点续传

- `internal/api/files.go`：`Download` 改用 `http.ServeContent` 输出已打开的 `io.ReadSeekCloser`，自动声明 `Accept-Ranges: bytes`：携带合法 `Range` 返回 206 与 `Content-Range`，范围不可满足返回 416 并回显 `bytes */<size>`，未携带 `Range` 返回 200 全量；`Content-Type`、`Content-Disposition`（RFC 5987）与 `Cache-Control: no-store` 保持不变。新增 `downloadRecorder` 记录实际状态码与写失败，仅 200/206 且未写失败时写 `file.download` 审计，416 不写审计。
- `internal/api/files_test.go`：新增 `TestDownloadSupportsRange`，覆盖 `bytes=4-7` 命中 206（`Content-Range: bytes 4-7/16`、`Accept-Ranges: bytes`、部分内容一致、写 1 条审计）、越界范围 416（回显 `bytes */16` 且不新增审计）与无 `Range` 200 全量（`Content-Length` 与内容一致、再写 1 条审计）。
- `docs/api/openapi.json`：版本 0.10.0，下载操作新增 `RangeHeader` 参数与 206/416 响应、200/206 的 `Accept-Ranges` 响应头说明，描述同步为「200/206 成功写审计、416 不写」。

### 本轮增量：分片上传与断点续传协议设计

- `docs/decisions/ADR-0003-chunked-upload.md`：确定自定义分片协议（不引入 TUS）、PostgreSQL 为分片状态权威、Redis 仅可作缓存；设计 `upload_sessions` 与 `upload_parts` 两张表（迁移顺延 `0009_upload_sessions.sql`）、5 个 `/api/v1/files/uploads` 端点、`uploading → merging → completed/canceled/expired` 状态机、重复/乱序/并发同片与重启恢复处理、分片大小与数量边界（`chunk_size` 1MiB～64MiB、`chunk_count` 不超过 1024、默认 8MiB）、流式合并与磁盘峰值、租户隔离、幂等策略（分片在 handler 内以内容 SHA-256 作摘要）与审计动作。
- `docs/README.md`：阅读顺序加入 ADR-0003。
- `docs/standards/phase-gates.md`、`docs/components/backend/go.md`：同步「分片续传协议已设计、尚未实现」的准确状态。

### 本轮增量：分片上传与断点续传实现

- `deploy/migrations/0009_upload_sessions.sql`：新增 `upload_sessions`（含 `status` 检查约束、`expires_at`、`completed_file_id` 与上传者索引、`expires_at` 部分索引）与 `upload_parts`（主键 `(upload_id, part_index)`）；未在 PostgreSQL 16 执行。
- `internal/upload/store.go`、`store_test.go`：`Store` 接口与 `PostgresStore`，提供 `Create`/`Get`/`ListParts`/`AddPart`/`DeletePart`/`BeginMerge`/`AbortMerge`/`MarkCompleted`/`Cancel`/`ListExpired`/`MarkExpired`；全部 SQL 强制 `tenant_id` 与 `uploader_user_id`，`AddPart` 使用 `INSERT ... SELECT WHERE EXISTS ... ON CONFLICT DO NOTHING` 并在冲突后返回既有摘要，`BeginMerge` 在事务内 `SELECT ... FOR UPDATE` 后转为 `merging`；补 sqlmock 校验创建/查询/冲突/状态冲突/过期/清理参数。
- `internal/upload/cleanup.go`：`RunCleanup` 启动先跑一轮、之后按配置间隔运行，`CleanupOnce` 逐会话先 `RemoveChunks` 再 `MarkExpired` 并写 `file.upload.expire` 审计。
- `internal/api/uploads.go`、`uploads_test.go`：五个端点处理器，含会话创建（分片大小钳制与范围校验、摘要归一化）、断点续传查询（`HeadObject` 剔除缺失分片）、分片上传（staging 流式写入、`X-Chunk-SHA256` 校验、处理器内幂等、同片同摘要 204 / 不同摘要 409）、流式合并（`BeginMerge`、`MultiReader`、大小与摘要校验、`MoveObject`、写元数据、标记完成）与取消（幂等 204、状态冲突 409）；补会话创建、完整上传、分片幂等、分片冲突、大小/摘要校验、缺片回滚、过期与不存在、取消幂等、磁盘缺失分片等测试。
- `internal/storage/storage.go`、`storage_test.go`：新增 `RemoveChunks`，仅删除 `tenant/chunks/<upload_id>`，键先经 `pathForKey` 校验；`WalkObjects` 跳过 `chunks` 目录。
- `internal/config/config.go`、`config_test.go`、`configs/aggrelay-api.yaml.example`：`FileStorage` 新增 `ChunkSizeBytes`（默认 8 MiB、范围 1～64 MiB）、`UploadSessionTTLHours`（默认 24、范围 1～168）、`UploadCleanupIntervalMinutes`（默认 60、范围 1～1440），并提供 `UploadSessionTTL()`/`UploadCleanupInterval()`；补边界校验。
- `internal/audit/recorder.go`：新增 `ActionFileUploadCreate/Chunk/Cancel/Expire`。
- `internal/app/app.go`：组装 `upload.NewPostgresStore` 与 `api.NewUploadHandler`，注册五条 `/api/v1/files/uploads` 路由（创建、完成、取消叠加幂等中间件，分片 PUT 在处理器内集成幂等），并在清理上下文启动 `upload.RunCleanup`。
- `docs/api/openapi.json`：版本 0.11.0，新增五个分片上传操作、`UploadId`/`PartIndex`/`ChunkSHA256` 参数、`UploadCreateRequest`/`UploadCreateResponse`/`UploadSessionResponse` 模式与 `Gone`（410）响应；写操作声明 `IdempotencyKey`、409、413。

### 本轮增量：列表键集游标分页与文件名过滤

- `internal/filemeta/filemeta.go`、`filemeta_test.go`：`ListByTenant` 由 `LIMIT/OFFSET` 改为键集游标，新增 `ListOptions{Limit, FileName, After, AfterID}`；首页查询 `ORDER BY created_at DESC, id DESC LIMIT $3`，续页追加 `AND (created_at, id) < ($3::timestamptz, $4::uuid)`；`file_name` 过滤用 `POSITION(lower($2) IN lower(file_name)) > 0` 做大小写不敏感字面子串匹配；存储层取 `limit+1` 条供处理器判断下一页；租户、条数、游标标识、过滤编码与长度均做校验，非法返回 `ErrInvalidArgument`。
- `internal/api/files.go`、`files_test.go`：`List` 改用 `ListOptions`，响应改为 `items/limit/next_cursor`；新增 `parseListQuery`（`limit` 1～100、`file_name` 1～255 字节合法 UTF-8 且无控制字符）、`encodeListCursor`/`decodeListCursor`（`base64.RawURLEncoding` 编码 `RFC3339Nano|uuid`，严格解析）。测试覆盖默认分页无游标、首页游标续读次页、大小写不敏感文件名过滤、空 `items` 与空 `next_cursor`、非法 `limit`/`cursor`/超长 `file_name` 与存储错误。
- `docs/api/openapi.json`：列表操作参数由 `offset` 改为 `cursor` 与可选 `file_name`，`FileListResponse` 必填字段改为 `items/limit/next_cursor`，描述同步为键集游标与字面子串过滤。

## 真实命令与结果

在仓库根目录 PowerShell 依次执行：

```powershell
gofmt -l ./internal ./cmd
go build ./...
go vet ./...
go test ./...
go test -race ./...
node --test tests/gates/docs.test.mjs tests/gates/resource-budget.test.mjs tests/gates/config-templates.test.mjs tests/gates/openapi.test.mjs
```

| 命令 | 结果 |
|---|---|
| `gofmt -l ./internal ./cmd` | 无输出（无未格式化文件），通过 |
| `go build ./...` | 通过（退出码 0） |
| `go vet ./...` | 通过（退出码 0，无告警） |
| `go test ./...` | 18 个含测试包全部通过（另有 2 个 cmd 入口包无测试文件），无失败 |
| `go test -race ./...` | 18 个含测试包全部通过，无数据竞争 |
| `node --test ...` | 21 项全部通过（docs 4 项 + 资源预算 5 项 + 配置模板 6 项 + OpenAPI 契约 6 项） |

文件相关新增测试覆盖的关键断言：

- 存储：put/get/head/delete 往返且 SHA-256 一致；等于上限可写入、超限返回 `ErrTooLarge` 且不落正式对象；读取中途失败不残留正式对象；失败路径不遗留 `.upload-` 临时文件；`MoveObject` 支持临时转正式并自动创建目标目录；空根目录拒绝构造；缺失对象返回 `ErrNotFound`；空键、`/` 或 `\` 开头、`..`、反斜杠、大写、控制字符、中文与空格键全部拒绝。
- 元数据：insert 绑定九列参数并校验 UUID、摘要长度、负大小与非法状态；`GetByTenantAndID` SQL 静态断言包含 `tenant_id = $1::uuid AND id = $2::uuid`；租户不匹配与缺失返回 `ErrNotFound`；唯一冲突映射 `ErrConflict`；数据库错误上抛。
- 上传：成功 201 且响应含 `id/file_name/size_bytes/sha256/content_type`，元数据租户与上传者取自 JWT 声明，对象键为服务端生成的受控字符集且不含客户端文件名，staging 目录清空，写 `file.upload` 审计；同键同内容重放首次响应并标记 `Idempotency-Replayed`，不重复写元数据；同键不同内容 409 `idempotency_key_reused` 并写 `idempotency.conflict` 审计；处理中 409 与 `Retry-After: 1`；超限（注入 16 字节上限）返回 413 `file_size_too_large`；缺键/短键/含空格键返回 400 `invalid_idempotency_key`；缺名、CR/LF、控制字符与超长名返回 400 `invalid_file_name`；元数据插入失败清理对象并释放占位，根目录无残留。
- 下载：成功 200，`Content-Type`、`Content-Length` 与 `Content-Disposition: attachment; filename*=UTF-8''%E8%AE%BE...` 编码正确，内容逐字节一致，写 `file.download` 审计；`Range: bytes=4-7` 命中返回 206、`Content-Range: bytes 4-7/16` 与 `Accept-Ranges: bytes`，仅返回对应区间且写审计；越界范围返回 416 并回显 `bytes */16`、不写审计；无 `Range` 返回 200 全量与正确 `Content-Length`；跨租户、不存在、非 active 与非法 UUID 统一 404 `file_not_found`；对象缺失返回 500 `internal_error`；`filename*` 编码将 CR/LF 与空格全部转义，杜绝响应头注入。
- 秒传：同租户同上传者命中返回 200 元数据与 `Cache-Control: no-store`，大写摘要归一化后同样命中，且不写审计；空、过短、非十六进制与过长摘要返回 400 `invalid_file_hash`；跨租户、跨用户与未命中返回 404 `file_hash_not_found`；存储错误返回 500 `internal_error`；SQL 静态断言包含 `tenant_id`、`uploader_user_id`、`sha256` 与 `status = 'active'` 过滤。
- 列表：未指定分页时回显 `limit=50` 且 `next_cursor` 为空并按创建时间倒序返回；`limit=1` 首页只含较新文件且 `next_cursor` 非空，用该游标续读次页只含较旧文件且 `next_cursor` 为空；`file_name=REPORT` 大小写不敏感地只返回匹配文件；空结果显示 `"items":[]` 与 `"next_cursor":""`；`limit=0/101/abc`、`cursor=bad-cursor` 与超长 `file_name` 返回 400 `invalid_request`；存储错误返回 500 `internal_error`；不写审计；SQL 静态断言包含 `tenant_id`、`status = 'active'`、`POSITION(lower($2) IN lower(file_name))`、`ORDER BY created_at DESC, id DESC`、`LIMIT $3` 与 `(created_at, id) < ($3::timestamptz, $4::uuid)`。
- 删除：成功 204 无响应体且 `Cache-Control: no-store`，元数据转为 `deleted`，磁盘对象被清理，写 1 条 `file.delete` 审计；重复删除、跨租户、不存在、已删除状态与非法 UUID 统一 404 `file_not_found`，且不改变元数据、不清理对象；存储错误返回 500 `internal_error` 并保留对象；SQL 静态断言包含 `tenant_id`、`status = 'active'`、`SET status = 'deleted'` 与 `deleted_at = now()`。
- 撤销删除：deleted 文件对象仍在时恢复为 active、写 1 条 `file.restore` 审计并返回 204 无响应体且 `Cache-Control: no-store`；已 active 再次恢复幂等返回 204 且不重复写审计；对象已被清理返回 409 `file_object_missing` 且不改变状态、不写审计；跨租户、不存在与非法 UUID 统一 404 `file_not_found`；存储错误返回 500 `internal_error` 且保留原状态；SQL 静态断言包含 `tenant_id`、`id`、`status = 'deleted'`、`SET status = 'active'` 与 `deleted_at = NULL`。
- 保留期清理：到期文件先删除对象再物理删除元数据，计数 1 并写 `file.purge` 审计；对象删除失败时保留元数据、不计数、不写审计；对象返回 `storage.ErrNotFound` 仍物理删除元数据；元数据已消失不计数不写审计；候选查询失败返回 0；无候选只查询一次；上下文取消不查询；调度协程随上下文取消立即退出。
- staging 清理：只删除超过保留期的 staging 文件，未过期文件与正式对象保持不变；空截止时间返回错误；上下文取消立即返回且不删除；空根目录返回 `(0, nil)`；调度协程在取消前先执行一轮。
- 磁盘对账：过期孤儿对象删除并写 `file.purge` 审计（租户取自对象键）；宽限期内孤儿保留；删除前复核仍被引用则跳过；元数据有而磁盘无只计缺失、不删除元数据；磁盘遍历失败时不查询元数据；上下文取消不产生统计；对象键 keyset 分页与租户标识解析正确。
- 分片上传：创建会话默认分片大于文件时钳制为文件大小，显式分片越界/大于文件/非法 JSON/未知字段/非法文件名/超大文件分别返回 400 或 413；完整上传按序合并、校验摘要、写 1 条 `file.upload` 审计并返回 201，重复完成返回 201 与既有元数据；分片 PUT 首次 204，同键同内容重放与同片同摘要重复上传均 204，同片不同摘要 409 `chunk_conflict`；分片大小不符 400 `upload_size_mismatch`，`X-Chunk-SHA256` 不符 400 `invalid_chunk_hash`，超限 413 `file_size_too_large`；缺片或摘要不符时合并失败并回退 `uploading`；过期会话 410 `upload_expired`、不存在 404 `upload_not_found`；取消幂等返回 204 且不重复审计；查询会话跳过记录存在但磁盘缺失的分片；依赖为空或非法构造参数拒绝构造。

## 资源变化

- 未新增进程、端口或连接池；新增四个后台清理协程（保留期物理清理、staging 残留清理、磁盘对账、上传会话过期清理），与幂等、安全事件清理共用同一取消上下文；保留期清理按 `PurgeIntervalMinutes`（默认 60 分钟）运行、单轮最多 10 批 × 100 条，staging 清理每小时运行、保留 1 小时，磁盘对账每 6 小时运行、孤儿宽限期 24 小时，上传会话清理按 `UploadCleanupIntervalMinutes`（默认 60 分钟）运行、单批 100 条。
- 磁盘新增 `FileStorage.RootDir` 目录（默认 `./data/files`），启动时创建；上传对象按 `tenant_id/年月/uuid` 落盘，分片存放于 `tenant/chunks/<upload_id>/<index>`，临时文件失败即清理；逻辑删除后超过保留期（默认 168 小时）由后台协程删除对象与元数据，已完成或取消的会话分片目录会即时清理，过期会话由清理协程删除。
- 单次上传与分片上传内存占用均为流式缓冲，不整体载入请求体；分片合并按顺序打开分片读句柄，未单独设置上传并发与带宽配额。

## 未解决问题

- 上传/下载与普通 API 共享并发额度，大文件长连接可能挤占其他接口；未单独隔离并发与带宽。
- 启动校验已要求 HTTP `MaxBytes` 不小于 `FileStorage.MaxUploadBytes`（示例均为 100 MiB），大文件不会再被原生中间件提前拒绝；但该上限为全局值，普通接口与上传共用，未按路由区分。
- 进程崩溃可能残留 `<tenant>/staging/` 临时对象，已由启动首轮 + 每小时运行的 `PruneStaging` 清理（保留 1 小时）；`files` 表与磁盘对象仍无全量对账，孤儿正式对象、元数据指向缺失对象与 staging 空目录均未自动处理。
- 上传幂等在 handler 内集成：占位成功但后续失败时保留 1 分钟处理中占位，期间同键重试返回 409，由租约过期兜底。
- 下载已支持 Range 断点续传（206/416，`http.ServeContent`），但仍为「打开文件后 Seek」的单机本地磁盘实现：未验证真实网络中断后续传、`If-Range`/多区间组合与对象存储后端的范围读取；客户端在响应写出中途断连时无法回写状态码或重试，且当前按 200/206 与写失败判定成功审计，客户端部分读取仍可能记为成功。
- 秒传仅允许同租户同上传者复用，跨用户去重未开放；查询只返回元数据，复用后是否新增引用计数或共享对象尚未设计，删除与生命周期管理缺位。
- 秒传的 `ORDER BY created_at DESC LIMIT 1` 与 `(tenant_id, sha256)` 组合索引未在真实 PostgreSQL 验证，当前迁移只有 `(tenant_id, created_at DESC)` 索引，缺少 `uploader_user_id`/`sha256` 复合索引可能带来扫描开销。
- 列表已改为键集游标分页并支持 `file_name` 子串过滤，避免深偏移线性扫描；但字面匹配不走索引，大表下仍需 trigram 或专用索引；`(created_at, id)` 行值比较、`RFC3339Nano` 与 PostgreSQL 时间精度往返、中文与大小写表现未在真实 PostgreSQL 与真实数据量下验证；排序参数（如按大小/名称）仍未提供。
- 逻辑删除记录 `deleted_at` 后由后台协程在保留期到期时先删对象再物理删除元数据，但清理为进程内协程：多实例部署会重复处理同一批记录（依赖删除幂等，无分布式锁）；清理期间对象删除长期失败会持续占用候选批次；`0008_files_deleted_at.sql` 未在 PostgreSQL 16 执行。
- 撤销删除已实现 `deleted → active`，但恢复前只校验对象存在，无法恢复已被物理清理的文件（返回 409 `file_object_missing`）；恢复与物理清理并发时存在「恢复前对象仍在、恢复写入前被清理」的窄窗口，未加分布式锁；`Restore` 的 `UPDATE ... WHERE status='deleted'` 与并发删除/恢复的真实加锁行为未验证。若恢复后立即进入列表但对象清理线程已删除文件，仍可能出现不可下载项，需在真实环境验证。
- 磁盘对账会把全量磁盘对象键载入内存，大目录下的内存占用与扫描耗时不设上限，也无分批限速；元数据指向缺失对象只告警，需人工恢复；宽限期仅依赖文件修改时间，未在真实多实例/慢磁盘环境验证；对账删除孤儿对象不可恢复。
- 分片上传的 `0009_upload_sessions.sql` 未在 PostgreSQL 16 执行，会话存取、`BeginMerge` 行锁、分片冲突与过期清理仅由 `go-sqlmock` 与进程内桩验证，未验证真实并发合并与 PgBouncer 事务池下的行锁行为。
- 分片合并单请求内顺序打开全部分片读句柄并以有界缓冲串行复制，`chunk_count` 上限 1024，文件句柄压力与大文件合并耗时未实测；合并失败回退 `uploading` 依赖后续重试，进程崩溃可能长时间停留在 `merging`，需等待清理协程按过期时间处理。
- 分片 PUT 的幂等占位与最终落盘不在同一事务，占位成功后失败会保留 1 分钟处理中占位；会话过期清理与合并完成均为进程内协程，多实例同时运行对同一会话重复尝试依赖操作幂等，未做分布式锁。
- 断点续传查询逐个 `HeadObject` 校验分片，大分片数下的时延未测；磁盘对象被外部删除时只清理分片记录，不修复会话整体状态。`MarkCompleted` 失败仅记日志，可能出现文件已可用而会话仍为 `merging` 的窗口。

## 风险等级

中：文件读写与保留期清理逻辑仅有本机单元测试与静态门禁，未连接真实 PostgreSQL 16、未做真实大文件/并发/磁盘满验证，未验证多实例共享存储与并发清理场景；上传幂等与元数据写入非同一事务存在已知窗口。安全控制（租户隔离查询、对象键服务端生成、文件名过滤、大小限幅、审计）已按骨架要求实现并有测试锁定。状态维持「未验证可部署」，不具备上线条件。

## 下一阶段计划

1. 待目标环境可用后，在 PostgreSQL 16 执行全部迁移（含 `0006_files.sql` 与 `0009_upload_sessions.sql`）并做真实上传/下载、分片合并、幂等与租户隔离集成测试。
2. 分片上传与断点续传已实现（会话表、5 个端点、流式合并、过期清理与幂等），待补多实例过期清理与合并的分布式互斥、`merging` 僵尸会话恢复，以及跨用户去重、秒传对象引用计数与 `(tenant_id, uploader_user_id, sha256)` 复合索引；列表已改为游标分页并支持文件名过滤，待补列表过滤索引与真实数据量下的游标翻页验证。
3. 多文件、版本管理、有效期与审核接入；保留期到期物理清理与撤销删除已实现，待补多实例互斥、恢复与清理的并发保护、以及恢复后可下载性校验。
4. 元数据指向缺失对象的恢复流程与运维告警接入（孤儿对象清理已实现）。
5. 组织内分发、回执与反馈，任务下达闭环。
6. 上传/下载并发与带宽配额隔离（独立信号量与限速），上传配额。
7. 完成 G3 的 Ubuntu 24.04 原生基础设施验证；G3 通过前所有新增能力维持「未验证可部署」。
