-- 阶段 5：文件元数据表。
-- 二进制内容不入库，仅存元数据；对象键由服务端按 tenant_id/年月/uuid 生成，
-- 绝不包含客户端文件名，磁盘布局与 object_key 一一对应。
-- 租户隔离由查询条件强制携带 tenant_id；列表按租户与创建时间倒序查询。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS files (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    uploader_user_id UUID NOT NULL,
    -- 展示名来自请求头，写入前已校验 UTF-8、拒绝 CR/LF 并限制长度，不参与对象键拼接。
    file_name TEXT NOT NULL,
    -- 对象键只允许受控字符集，唯一约束避免对象覆盖。
    object_key TEXT NOT NULL UNIQUE,
    -- 流式上传时同步计算的 SHA-256，十六进制小写，长度固定 64。
    sha256 CHAR(64) NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes >= 0),
    content_type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT files_status_check CHECK (status IN ('active')),
    CONSTRAINT files_name_check CHECK (char_length(file_name) BETWEEN 1 AND 255),
    CONSTRAINT files_sha256_check CHECK (char_length(sha256) = 64)
);

-- 租户内文件列表按创建时间倒序查询。
CREATE INDEX IF NOT EXISTS files_tenant_created_idx
    ON files (tenant_id, created_at DESC);

COMMIT;
