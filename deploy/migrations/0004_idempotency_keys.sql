-- 阶段 4：幂等 Inbox 表。
-- 关键幂等以 (tenant_id, scope, idempotency_key) 唯一索引保证，不依赖 Redis。
-- 租户隔离由查询条件强制携带 tenant_id；同一幂等键在同一作用域内只允许一条记录。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS idempotency_keys (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- scope 由「HTTP 方法 + 路径」组成，用于区分不同接口上的同名幂等键。
    scope TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    -- 请求体 SHA-256，用于识别「同键不同参数」并拒绝复用。
    request_hash TEXT NOT NULL,
    status TEXT NOT NULL,
    response_status INTEGER,
    response_content_type TEXT,
    response_body BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    -- 处理中记录为短租约，完成后的记录为保留期截止时间，依据 expires_at 清理。
    expires_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT idempotency_keys_status_check CHECK (status IN ('in_progress', 'completed')),
    CONSTRAINT idempotency_keys_scope_check CHECK (char_length(scope) BETWEEN 1 AND 256),
    CONSTRAINT idempotency_keys_key_check CHECK (char_length(idempotency_key) BETWEEN 1 AND 128),
    CONSTRAINT idempotency_keys_hash_check CHECK (char_length(request_hash) = 64)
);

-- 幂等唯一性由数据库保证，应用层「先查再插」不作为正确性依据。
CREATE UNIQUE INDEX IF NOT EXISTS idempotency_keys_unique_idx
    ON idempotency_keys (tenant_id, scope, idempotency_key);

-- 过期清理按 expires_at 扫描，避免全表扫描。
CREATE INDEX IF NOT EXISTS idempotency_keys_expires_idx
    ON idempotency_keys (expires_at);

COMMIT;
