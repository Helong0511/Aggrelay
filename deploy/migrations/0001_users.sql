-- 阶段 4：初始化用户表。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。
-- 用户名在写入前统一转为小写，登录查询按精确值匹配。

BEGIN;

CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT users_status_check CHECK (status IN ('active', 'disabled', 'locked'))
);

-- 同一租户内未删除的用户名唯一，不同租户可复用同名用户。
CREATE UNIQUE INDEX IF NOT EXISTS users_tenant_username_uniq
    ON users (tenant_id, username)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS users_tenant_status_idx
    ON users (tenant_id, status)
    WHERE deleted_at IS NULL;

COMMIT;
