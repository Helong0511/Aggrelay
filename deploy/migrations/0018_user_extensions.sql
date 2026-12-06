-- 阶段 9：用户主体类型 + 用户扩展能力（谷歌验证码 / 其它平台授权登录信息）。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。
--
-- 领域约定（用户于 2026-12-07 明确要求，禁止回退）：
--   「用户 / 管理员 / 财务 / 营运 / 操作员」只是平台侧的用户角色，不是独立账号类型；
--   「代理 / 客户 / 下游」是其它类型的用户，与平台用户一样统统归用户管理，共用 users 表、
--   同一套认证与授权链路。区分维度是 users.subject_type，不是账号表、租户或角色。
--   角色只描述「能做什么」，主体类型描述「是谁」，两者正交且不得互相替代。
--
-- 设计边界（G16 门禁会校验）：
--   1. 纯 additive：只新增表、列、约束、索引、视图与触发器，不改已应用迁移、不删业务数据。
--   2. TOTP 密钥与恢复码永不以明文入库：密钥用应用层 AES-256-GCM 加密后存 BYTEA，
--      恢复码只存 SHA-256 摘要；视图与审计不得暴露密文、票据标识或第三方令牌。
--   3. 第三方平台只登记元数据与外部身份快照，client_secret / access_token 由环境变量或
--      密钥管理系统注入，本表只保存 credential_ref 引用，绝不保存令牌明文。
--   4. 权限点回填必须同步 app.go permitted()、前端清单、bootstrap 与基线迁移（0019）。
--   5. 所有 updated_at 由 0016 的统一触发器函数维护，新表纳入同一清单。

BEGIN;

-- ============================================================================
-- 1. users 主体类型与扩展属性
-- ============================================================================
ALTER TABLE users ADD COLUMN IF NOT EXISTS subject_type TEXT NOT NULL DEFAULT 'platform';
ALTER TABLE users ADD COLUMN IF NOT EXISTS parent_user_id UUID;
ALTER TABLE users ADD COLUMN IF NOT EXISTS external_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS profile JSONB NOT NULL DEFAULT '{}'::jsonb;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_subject_type_check;
-- NOT VALID：只约束新写入，不追溯校验历史行，避免迁移被历史数据阻断。
ALTER TABLE users ADD CONSTRAINT users_subject_type_check
    CHECK (subject_type IN ('platform', 'agent', 'customer', 'downstream')) NOT VALID;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_external_ref_check;
ALTER TABLE users ADD CONSTRAINT users_external_ref_check
    CHECK (octet_length(external_ref) <= 128 AND external_ref !~ '[\r\n]') NOT VALID;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_profile_check;
ALTER TABLE users ADD CONSTRAINT users_profile_check
    CHECK (jsonb_typeof(profile) = 'object' AND octet_length(profile::text) <= 65536) NOT VALID;
-- 自引用上级：跨租户归属由应用层强制，数据库只保证引用的用户存在。
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_parent_user_fk;
ALTER TABLE users ADD CONSTRAINT users_parent_user_fk
    FOREIGN KEY (parent_user_id) REFERENCES users (id) ON DELETE SET NULL NOT VALID;

CREATE INDEX IF NOT EXISTS users_tenant_subject_created_idx
    ON users (tenant_id, subject_type, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS users_tenant_parent_idx
    ON users (tenant_id, parent_user_id)
    WHERE deleted_at IS NULL AND parent_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS users_tenant_external_ref_idx
    ON users (tenant_id, external_ref)
    WHERE deleted_at IS NULL AND external_ref <> '';
CREATE INDEX IF NOT EXISTS users_profile_gin_idx
    ON users USING GIN (profile);

-- ============================================================================
-- 2. 平台侧业务角色回填：财务 / 营运 / 操作员
--    它们是「平台用户的角色」，不是用户类型；不设默认角色，避免触发唯一索引冲突。
-- ============================================================================
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, false, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('finance',    '财务',   '平台侧财务角色，负责结算与对账相关功能', 40),
    ('operations', '营运',   '平台侧营运角色，负责日常运营与配置',     50),
    ('operator',   '操作员', '平台侧操作员角色，负责执行类操作',       60)
) AS v(name, display_name, description, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = v.name
)
ON CONFLICT DO NOTHING;

-- ============================================================================
-- 3. 用户谷歌验证码（TOTP / RFC 6238）状态
-- ============================================================================
CREATE TABLE IF NOT EXISTS user_mfa (
    user_id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- AES-256-GCM 密文（nonce || ciphertext）；明文密钥只在生成响应里返回一次。
    totp_secret_enc BYTEA,
    pending_secret_enc BYTEA,
    pending_created_at TIMESTAMPTZ,
    enabled BOOLEAN NOT NULL DEFAULT false,
    confirmed_at TIMESTAMPTZ,
    last_verified_at TIMESTAMPTZ,
    -- 登录挑战使用的时间步，防止同一 30 秒窗口内重放验证码。
    last_login_step BIGINT NOT NULL DEFAULT 0,
    -- 一次性挑战票据标识，防止同一票据反复换取访问令牌。
    last_challenge_jti TEXT NOT NULL DEFAULT '',
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    -- 恢复码只保存 SHA-256 十六进制摘要，明文只在生成时返回一次。
    recovery_codes JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT user_mfa_enabled_check
        CHECK (enabled = false OR totp_secret_enc IS NOT NULL),
    CONSTRAINT user_mfa_failed_check CHECK (failed_attempts >= 0 AND failed_attempts <= 1000000),
    CONSTRAINT user_mfa_step_check CHECK (last_login_step >= 0),
    CONSTRAINT user_mfa_jti_check CHECK (octet_length(last_challenge_jti) <= 128),
    CONSTRAINT user_mfa_recovery_check CHECK (jsonb_typeof(recovery_codes) = 'array')
);

ALTER TABLE user_mfa DROP CONSTRAINT IF EXISTS user_mfa_user_fk;
ALTER TABLE user_mfa ADD CONSTRAINT user_mfa_user_fk
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

CREATE UNIQUE INDEX IF NOT EXISTS user_mfa_tenant_user_uniq
    ON user_mfa (tenant_id, user_id);
CREATE INDEX IF NOT EXISTS user_mfa_tenant_enabled_idx
    ON user_mfa (tenant_id, enabled)
    WHERE enabled;

-- ============================================================================
-- 4. 其它平台授权登录目录（元数据，不含任何秘密）
-- ============================================================================
CREATE TABLE IF NOT EXISTS external_identity_providers (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL DEFAULT 'oauth2',
    authorization_endpoint TEXT NOT NULL DEFAULT '',
    token_endpoint TEXT NOT NULL DEFAULT '',
    userinfo_endpoint TEXT NOT NULL DEFAULT '',
    issuer TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    is_system BOOLEAN NOT NULL DEFAULT false,
    -- 只放非秘密配置（scope、按钮文案等）；client_id / client_secret 从环境变量注入。
    config JSONB NOT NULL DEFAULT '{}'::jsonb,
    sort_order INTEGER NOT NULL DEFAULT 100,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT external_providers_name_check CHECK (name ~ '^[a-z0-9._-]{1,64}$'),
    CONSTRAINT external_providers_protocol_check
        CHECK (protocol IN ('oauth2', 'oidc', 'saml', 'api_key')),
    CONSTRAINT external_providers_display_check CHECK (octet_length(display_name) <= 128),
    CONSTRAINT external_providers_config_check CHECK (jsonb_typeof(config) = 'object'),
    CONSTRAINT external_providers_sort_check CHECK (sort_order BETWEEN 0 AND 100000),
    CONSTRAINT external_providers_unique UNIQUE (name)
);

-- 端点使用 RFC 2606 保留示例域；真实地址由派生平台在部署配置中注入，母版仓库不固化。
INSERT INTO external_identity_providers
    (name, display_name, protocol, authorization_endpoint, token_endpoint,
     userinfo_endpoint, issuer, is_system, sort_order)
VALUES
    ('google',   'Google',       'oidc',   'https://auth.example.com/authorize', 'https://auth.example.com/token', 'https://auth.example.com/userinfo', 'https://accounts.example.com', true, 10),
    ('github',   'GitHub',       'oauth2', 'https://auth.example.com/login/oauth/authorize', 'https://auth.example.com/login/oauth/access_token', 'https://api.example.com/user', '', true, 20),
    ('wechat',   '微信',          'oauth2', 'https://auth.example.com/connect/qrconnect', 'https://auth.example.com/sns/oauth2/access_token', 'https://auth.example.com/sns/userinfo', '', true, 30),
    ('dingtalk', '钉钉',          'oauth2', 'https://auth.example.com/sns/authorize', 'https://auth.example.com/sns/token', 'https://auth.example.com/sns/userinfo', '', true, 40),
    ('alipay',   '支付宝',        'oauth2', 'https://auth.example.com/publicapp/authorize', 'https://auth.example.com/system/oauth2/token', 'https://auth.example.com/userinfo/share', '', true, 50),
    ('custom',   '自定义平台',    'oauth2', '', '', '', '', false, 900)
ON CONFLICT (name) DO NOTHING;

-- ============================================================================
-- 5. 用户与其它平台账号的绑定关系及外部资料快照
-- ============================================================================
CREATE TABLE IF NOT EXISTS user_external_identities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    user_id UUID NOT NULL,
    provider TEXT NOT NULL,
    provider_user_id TEXT NOT NULL,
    provider_username TEXT NOT NULL DEFAULT '',
    email TEXT NOT NULL DEFAULT '',
    display_name TEXT NOT NULL DEFAULT '',
    avatar_url TEXT NOT NULL DEFAULT '',
    -- 其它平台返回的公开资料（昵称、地区、扩展字段等），由管理员或授权回调写入。
    profile JSONB NOT NULL DEFAULT '{}'::jsonb,
    scopes TEXT NOT NULL DEFAULT '',
    -- 令牌在密钥管理系统中的引用；本表不存 access_token / refresh_token 明文。
    credential_ref TEXT NOT NULL DEFAULT '',
    token_expires_at TIMESTAMPTZ,
    linked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT user_external_provider_user_check CHECK (octet_length(provider_user_id) BETWEEN 1 AND 255),
    CONSTRAINT user_external_status_check CHECK (status IN ('active', 'revoked')),
    CONSTRAINT user_external_profile_check
        CHECK (jsonb_typeof(profile) = 'object' AND octet_length(profile::text) <= 65536),
    CONSTRAINT user_external_email_check
        CHECK (octet_length(email) <= 254 AND email !~ '[\r\n]'),
    CONSTRAINT user_external_credential_check
        CHECK (octet_length(credential_ref) <= 255 AND credential_ref !~ '[\r\n]')
);

ALTER TABLE user_external_identities DROP CONSTRAINT IF EXISTS user_external_user_fk;
ALTER TABLE user_external_identities ADD CONSTRAINT user_external_user_fk
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;
ALTER TABLE user_external_identities DROP CONSTRAINT IF EXISTS user_external_provider_fk;
-- 外键保证 provider 已在目录登记，杜绝「幽灵平台」绑定。
ALTER TABLE user_external_identities ADD CONSTRAINT user_external_provider_fk
    FOREIGN KEY (provider) REFERENCES external_identity_providers (name) ON DELETE RESTRICT;

CREATE UNIQUE INDEX IF NOT EXISTS user_external_tenant_provider_uid_uniq
    ON user_external_identities (tenant_id, provider, provider_user_id)
    WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS user_external_tenant_user_idx
    ON user_external_identities (tenant_id, user_id, linked_at DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS user_external_tenant_provider_time_idx
    ON user_external_identities (tenant_id, provider, linked_at DESC)
    WHERE deleted_at IS NULL;

-- ============================================================================
-- 6. 新权限点回填（与 app.go permitted()、前端清单、bootstrap 四处同源）
-- ============================================================================
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/user-extensions',           'GET',    'userExtensions',      '用户扩展查看',     '查看主体类型、扩展属性与平台目录',         false, 810),
    ('/api/v1/user-extensions',           'PUT',    'userExtensions',      '用户扩展设置',     '设置主体类型、上级、外部编号与扩展属性',   true,  811),
    ('/api/v1/user-mfa',                  'GET',    'userMfa',             '谷歌验证码查看',   '查看 TOTP 状态（不含密钥）',               true,  820),
    ('/api/v1/user-mfa',                  'POST',   'userMfa',             '谷歌验证码生成验证', '生成密钥、首次绑定验证与日常验证',        true,  821),
    ('/api/v1/user-mfa',                  'PUT',    'userMfa',             '谷歌验证码开关',   '开启或关闭谷歌验证码',                     true,  822),
    ('/api/v1/user-mfa',                  'DELETE', 'userMfa',             '谷歌验证码重置',   '清除密钥、恢复码与绑定状态',               true,  823),
    ('/api/v1/user-external-identities', 'GET',    'externalIdentity',    '第三方账号查看',   '查看用户绑定的其它平台账号',               false, 830),
    ('/api/v1/user-external-identities', 'POST',   'externalIdentity',    '第三方账号绑定',   '登记其它平台授权登录信息',                 true,  831),
    ('/api/v1/user-external-identities', 'PUT',    'externalIdentity',    '第三方账号设置',   '修改外部账号资料与状态',                   true,  832),
    ('/api/v1/user-external-identities', 'DELETE', 'externalIdentity',    '第三方账号解绑',   '撤销其它平台账号绑定',                     true,  833)
ON CONFLICT (object, action) DO NOTHING;

-- ============================================================================
-- 7. 只读视图：把所有可设置项以可查询结构体现，且全部脱敏
-- ============================================================================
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

-- ============================================================================
-- 8. 新表纳入统一 updated_at 触发器（复用 0016 的函数）
-- ============================================================================
CREATE OR REPLACE FUNCTION aggrelay_set_updated_at()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

DO $$
DECLARE
    target TEXT;
BEGIN
    FOREACH target IN ARRAY ARRAY[
        'user_mfa', 'external_identity_providers', 'user_external_identities'
    ] LOOP
        IF to_regclass('public.' || target) IS NOT NULL THEN
            EXECUTE format(
                'DROP TRIGGER IF EXISTS %I ON public.%I',
                'trg_' || target || '_updated_at', target
            );
            EXECUTE format(
                'CREATE TRIGGER %I BEFORE UPDATE ON public.%I '
                || 'FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at()',
                'trg_' || target || '_updated_at', target
            );
        END IF;
    END LOOP;
END;
$$;

COMMIT;
