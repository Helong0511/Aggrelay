-- ============================================================================
-- Aggrelay 标准平台全量基线 · 06 创建只读视图
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【事实源】下列 6 条语句逐字取自 deploy/migrations/0016 与 0018。
-- 【脱敏底线】视图不得输出 password_hash、TOTP 密钥密文、恢复码摘要、挑战票据标识、
--   access_token / refresh_token、client_secret 或请求体；MFA 状态只输出布尔派生列，
--   第三方绑定只输出 has_credential_ref 布尔标记。
-- 【用途】把「用户设置 / 角色 / 功能清单 / 用户扩展 / 谷歌验证码 / 第三方账号」以可查询
--   结构体现出来，供管理后台设置页与 DBA 审计直接读取。
-- ============================================================================

BEGIN;

-- 来源：0016_admin_configurable.sql
CREATE OR REPLACE VIEW v_user_settings AS
SELECT
    u.id::text                    AS user_id,
    u.tenant_id::text             AS tenant_id,
    u.username,
    u.display_name,
    u.email,
    u.phone,
    u.locale,
    u.timezone,
    u.notes,
    u.status,
    u.must_change_password,
    u.failed_login_attempts,
    u.locked_until,
    u.last_login_at,
    u.password_changed_at,
    u.created_at,
    u.updated_at,
    -- 以 JSON 文本输出，避免 database/sql 扫描 PostgreSQL text[] 的字面量格式差异。
    COALESCE(array_to_json(role_agg.roles)::text, '[]') AS roles,
    COALESCE(role_agg.role_count, 0)                    AS role_count
FROM users u
LEFT JOIN LATERAL (
    SELECT array_agg(c.v1 ORDER BY c.v1) AS roles, count(*) AS role_count
    FROM casbin_rule c
    WHERE c.ptype = 'g' AND c.v2 = u.tenant_id::text AND c.v0 = u.id::text
) role_agg ON true
WHERE u.deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql
CREATE OR REPLACE VIEW v_roles_catalog AS
SELECT
    r.id::text        AS role_id,
    r.tenant_id::text AS tenant_id,
    r.name,
    r.display_name,
    r.description,
    r.is_system,
    r.is_default,
    r.enabled,
    r.sort_order,
    r.created_at,
    r.updated_at,
    COALESCE(p.policy_count, 0) AS permission_count,
    COALESCE(b.binding_count, 0) AS user_count
FROM roles r
LEFT JOIN LATERAL (
    SELECT count(*) AS policy_count FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v1 = r.tenant_id::text AND c.v0 = r.name
) p ON true
LEFT JOIN LATERAL (
    SELECT count(DISTINCT c.v0) AS binding_count FROM casbin_rule c
    WHERE c.ptype = 'g' AND c.v2 = r.tenant_id::text AND c.v1 = r.name
) b ON true
WHERE r.deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql；0028 起暴露语义权限码 code。
DROP VIEW IF EXISTS v_permission_catalog;
CREATE OR REPLACE VIEW v_permission_catalog AS
SELECT
    pc.id,
    pc.object,
    pc.action,
    pc.module,
    pc.label,
    pc.description,
    pc.is_sensitive,
    pc.enabled,
    pc.sort_order,
    pc.code,
    pc.created_at,
    pc.updated_at,
    EXISTS (
        SELECT 1 FROM casbin_rule c
        WHERE c.ptype = 'p' AND c.v2 = pc.object AND c.v3 = pc.action
    ) AS in_use
FROM permission_catalog pc;

-- 来源：0018_user_extensions.sql
CREATE OR REPLACE VIEW v_user_extensions AS
SELECT
    u.id::text            AS user_id,
    u.tenant_id::text     AS tenant_id,
    u.username,
    u.display_name,
    u.subject_type,
    COALESCE(u.parent_user_id::text, '') AS parent_user_id,
    u.external_ref,
    u.profile,
    (SELECT count(*) FROM user_external_identities e
      WHERE e.tenant_id = u.tenant_id AND e.user_id = u.id
        AND e.deleted_at IS NULL AND e.status = 'active') AS active_identity_count,
    COALESCE(m.enabled, false) AS mfa_enabled,
    u.created_at,
    u.updated_at
FROM users u
LEFT JOIN user_mfa m ON m.user_id = u.id AND m.tenant_id = u.tenant_id
WHERE u.deleted_at IS NULL;

-- 来源：0018_user_extensions.sql
CREATE OR REPLACE VIEW v_user_mfa_status AS
SELECT
    user_id::text       AS user_id,
    tenant_id::text     AS tenant_id,
    enabled,
    -- 关闭只停用、不删除密钥；以布尔派生列告知前端是否还能重新开启或强制重置，
    -- 视图本身绝不输出密文列或票据标识。
    (COALESCE(totp_secret_enc, ''::bytea) <> ''::bytea
     OR COALESCE(pending_secret_enc, ''::bytea) <> ''::bytea) AS has_secret,
    confirmed_at,
    last_verified_at,
    (pending_secret_enc IS NOT NULL) AS has_pending,
    pending_created_at,
    failed_attempts,
    locked_until,
    jsonb_array_length(recovery_codes) AS recovery_codes_remaining,
    created_at,
    updated_at
FROM user_mfa;

-- 来源：0018_user_extensions.sql
CREATE OR REPLACE VIEW v_user_external_identities AS
SELECT
    e.id::text        AS identity_id,
    e.tenant_id::text AS tenant_id,
    e.user_id::text   AS user_id,
    e.provider,
    p.display_name    AS provider_display_name,
    p.protocol        AS provider_protocol,
    e.provider_user_id,
    e.provider_username,
    e.email,
    e.display_name,
    e.avatar_url,
    e.profile,
    e.scopes,
    (e.credential_ref <> '') AS has_credential_ref,
    e.token_expires_at,
    e.linked_at,
    e.last_login_at,
    e.status,
    e.created_at,
    e.updated_at
FROM user_external_identities e
JOIN external_identity_providers p ON p.name = e.provider
WHERE e.deleted_at IS NULL;

-- 视图中文注释
COMMENT ON VIEW v_user_settings IS '用户设置只读视图：含角色聚合，不含 password_hash';
COMMENT ON VIEW v_roles_catalog IS '角色目录视图：含绑定人数等统计';
COMMENT ON VIEW v_permission_catalog IS '功能点目录视图：含语义码与是否已被策略引用';
COMMENT ON VIEW v_user_extensions IS '用户扩展只读视图：主体类型与扩展属性';
COMMENT ON VIEW v_user_mfa_status IS '谷歌验证状态只读视图：仅布尔/计数，不含密钥与恢复码';
COMMENT ON VIEW v_user_external_identities IS '第三方账号绑定只读视图：仅 has_credential_ref，不含令牌';

COMMIT;
