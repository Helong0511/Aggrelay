-- 阶段 7：租户登记与注册审批。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。
-- 时间约定：所有业务表统一使用 TIMESTAMPTZ 存储 UTC 绝对时间，created_at 作为行级锚点，
-- 业务事件时间（如 submitted_at / reviewed_at）单独落列，展示时按用户时区换算。

BEGIN;

-- 租户登记表：为登录/注册提供可读的组织标识（slug），避免用户直接输入 UUID。
CREATE TABLE IF NOT EXISTS tenants (
    id UUID PRIMARY KEY,
    slug TEXT NOT NULL,
    name TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT tenants_status_check CHECK (status IN ('active', 'disabled')),
    CONSTRAINT tenants_slug_len CHECK (octet_length(slug) BETWEEN 1 AND 64),
    CONSTRAINT tenants_name_len CHECK (octet_length(name) BETWEEN 1 AND 128)
);

-- slug 大小写不敏感唯一。
CREATE UNIQUE INDEX IF NOT EXISTS tenants_slug_uniq ON tenants (lower(slug));

-- 从既有用户表回填最早的租户，赋予默认 slug。仅影响历史单租户部署。
INSERT INTO tenants (id, slug, name)
SELECT tenant_id, 'default', '默认组织'
FROM (
    SELECT tenant_id, MIN(created_at) AS first_at
    FROM users
    WHERE deleted_at IS NULL
    GROUP BY tenant_id
    ORDER BY first_at
    LIMIT 1
) t
ON CONFLICT DO NOTHING;

-- 注册申请：先落库为 pending，管理员/运营审核后才会在 users 表创建账号。
-- 密码仅保存哈希；提交时间、来源 IP、User-Agent 与审批信息全部留痕，便于追查恶意注册。
CREATE TABLE IF NOT EXISTS registration_requests (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    username TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    -- pending -> approved / rejected
    status TEXT NOT NULL DEFAULT 'pending',
    -- 提交事件锚点（UTC）
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    submitted_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
    -- 审批事件锚点（UTC）与审批人
    reviewed_by UUID,
    reviewed_at TIMESTAMPTZ,
    review_note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT registration_status_check CHECK (status IN ('pending', 'approved', 'rejected')),
    CONSTRAINT registration_username_len CHECK (octet_length(username) BETWEEN 3 AND 128),
    CONSTRAINT registration_email_len CHECK (octet_length(email) <= 254),
    CONSTRAINT registration_note_len CHECK (octet_length(review_note) <= 500)
);

-- 同一租户内同一用户名只允许存在一条待审批申请，防止重复刷单。
CREATE UNIQUE INDEX IF NOT EXISTS registration_pending_uniq
    ON registration_requests (tenant_id, username)
    WHERE status = 'pending';

-- 审核列表按状态与提交时间倒序、标识倒序做键集分页。
CREATE INDEX IF NOT EXISTS registration_tenant_status_time_idx
    ON registration_requests (tenant_id, status, submitted_at DESC, id DESC);

COMMIT;
