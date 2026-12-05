-- 阶段 5：分片上传会话与分片记录。
-- PostgreSQL 是分片状态的唯一权威，Redis 仅可作为缓存。
-- 会话与分片查询均强制携带 tenant_id / uploader_user_id 过滤；
-- 同一会话同一分片编号由 (upload_id, part_index) 唯一约束保证只允许一条记录。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS upload_sessions (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    uploader_user_id UUID NOT NULL,
    -- 展示名来自客户端，写入前已校验 UTF-8、拒绝 CR/LF 并限制长度，不参与任何路径拼接。
    file_name TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
    chunk_size BIGINT NOT NULL CHECK (chunk_size > 0),
    chunk_count INTEGER NOT NULL CHECK (chunk_count > 0),
    -- 客户端声明的整文件 SHA-256，可空；非空时合并完成后必须一致。
    expected_sha256 CHAR(64),
    status TEXT NOT NULL DEFAULT 'uploading',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    -- 合并成功后写入的文件标识，供重复 complete 幂等返回。
    completed_file_id UUID,
    CONSTRAINT upload_sessions_status_check
        CHECK (status IN ('uploading', 'merging', 'completed', 'canceled', 'expired')),
    CONSTRAINT upload_sessions_name_check CHECK (char_length(file_name) BETWEEN 1 AND 255),
    CONSTRAINT upload_sessions_sha256_check
        CHECK (expected_sha256 IS NULL OR char_length(expected_sha256) = 64)
);

-- 会话查询与状态流转均按租户 + 上传者 + 标识定位，避免跨租户探测。
CREATE INDEX IF NOT EXISTS upload_sessions_owner_idx
    ON upload_sessions (tenant_id, uploader_user_id, id);

-- 过期清理按 expires_at 扫描活跃会话，避免全表扫描。
CREATE INDEX IF NOT EXISTS upload_sessions_expires_idx
    ON upload_sessions (tenant_id, expires_at)
    WHERE status IN ('uploading', 'merging');

CREATE TABLE IF NOT EXISTS upload_parts (
    upload_id UUID NOT NULL,
    part_index INTEGER NOT NULL CHECK (part_index >= 0),
    size_bytes BIGINT NOT NULL CHECK (size_bytes > 0),
    -- 分片内容 SHA-256，十六进制小写，长度固定 64。
    sha256 CHAR(64) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (upload_id, part_index),
    CONSTRAINT upload_parts_sha256_check CHECK (char_length(sha256) = 64)
);

COMMIT;
