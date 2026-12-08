-- ============================================================================
-- Aggrelay 标准平台全量基线 · 02 创建表与字段
-- 目标 PostgreSQL 16 / UTF-8 / UTC。
--
-- 【事实源】deploy/migrations/0001~0019 的「最终态」合并，不是历史重放：
--   · 0007 先建 files_status_check('active') 再改成 ('active','deleted')，此处直接采用最终值；
--   · 0008 新增 files.deleted_at，0016 新增 users 11 列 / audit_logs 5 列 / casbin_rule 1 列，
--     0018 新增 users 4 列，全部合并到对应 CREATE TABLE 中。
-- 【约束分工】表内主键 / 唯一 / CHECK 在本文件；迁移中通过 ALTER TABLE ADD CONSTRAINT 追加的
--   24 个具名约束与跨表外键统一放在 03_create_constraints.sql，避免重复与顺序依赖。
-- 【不新增结构】不添加迁移中不存在的列、外键、RLS、分区或 schema；tenant_id 不建到 tenants 的
--   外键（与迁移保持一致，租户隔离由应用层查询条件强制），避免形成第二套 schema 事实源。
-- 【命名】内联无名约束在此显式命名（沿用 PostgreSQL 默认命名规则），便于审计与 G17 门禁比对。
-- 【幂等】全部 CREATE TABLE IF NOT EXISTS，可在失败修复后安全重跑安装脚本。
-- ============================================================================

BEGIN;

-- ----------------------------------------------------------------------------
-- 0. 迁移版本台账（与 internal/migrate/migrate.go createTableSQL 逐字一致）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ----------------------------------------------------------------------------
-- 1. 租户登记（0013）
-- ----------------------------------------------------------------------------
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

-- ----------------------------------------------------------------------------
-- 2. 用户主表（0001 基础 + 0016 详细设置 + 0018 主体类型与扩展）
--    平台用户与代理 / 客户 / 下游共用本表；subject_type 只是分类，角色只描述权限。
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    -- 阶段 8：可修改的用户详细资料
    display_name TEXT NOT NULL DEFAULT '',
    email TEXT NOT NULL DEFAULT '',
    phone TEXT NOT NULL DEFAULT '',
    locale TEXT NOT NULL DEFAULT 'zh-CN',
    timezone TEXT NOT NULL DEFAULT 'UTC',
    notes TEXT NOT NULL DEFAULT '',
    last_login_at TIMESTAMPTZ,
    password_changed_at TIMESTAMPTZ,
    must_change_password BOOLEAN NOT NULL DEFAULT false,
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    -- 阶段 9：主体类型与扩展属性
    subject_type TEXT NOT NULL DEFAULT 'platform',
    parent_user_id UUID,
    external_ref TEXT NOT NULL DEFAULT '',
    profile JSONB NOT NULL DEFAULT '{}'::jsonb,
    CONSTRAINT users_status_check CHECK (status IN ('active', 'disabled', 'locked'))
);

-- ----------------------------------------------------------------------------
-- 3. 审计日志（0002 + 0016 设置变更 before/after 快照）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS audit_logs (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    user_id UUID,
    action TEXT NOT NULL,
    resource TEXT NOT NULL DEFAULT '',
    result TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    client_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_username TEXT NOT NULL DEFAULT '',
    target_type TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    before_data JSONB,
    after_data JSONB,
    CONSTRAINT audit_logs_result_check CHECK (result IN ('success', 'failure'))
);

-- ----------------------------------------------------------------------------
-- 4. Casbin 策略与角色绑定（0003 + 0016 updated_at）
--    列序约定（internal/authz/adapter.go）：
--      p 规则 v0=角色, v1=租户, v2=对象, v3=动作；g 规则 v0=用户, v1=角色, v2=租户。
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS casbin_rule (
    id BIGSERIAL PRIMARY KEY,
    ptype VARCHAR(64) NOT NULL,
    v0 VARCHAR(256) NOT NULL DEFAULT '',
    v1 VARCHAR(256) NOT NULL DEFAULT '',
    v2 VARCHAR(256) NOT NULL DEFAULT '',
    v3 VARCHAR(256) NOT NULL DEFAULT '',
    v4 VARCHAR(256) NOT NULL DEFAULT '',
    v5 VARCHAR(256) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ----------------------------------------------------------------------------
-- 5. 幂等 Inbox（0004）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS idempotency_keys (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    scope TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    status TEXT NOT NULL,
    response_status INTEGER,
    response_content_type TEXT,
    response_body BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT idempotency_keys_status_check CHECK (status IN ('in_progress', 'completed')),
    CONSTRAINT idempotency_keys_scope_check CHECK (char_length(scope) BETWEEN 1 AND 256),
    CONSTRAINT idempotency_keys_key_check CHECK (char_length(idempotency_key) BETWEEN 1 AND 128),
    CONSTRAINT idempotency_keys_hash_check CHECK (char_length(request_hash) = 64)
);

-- ----------------------------------------------------------------------------
-- 6. 安全事件（0005）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS security_events (
    id UUID PRIMARY KEY,
    tenant_id UUID,
    user_id UUID,
    event_type TEXT NOT NULL,
    method TEXT NOT NULL DEFAULT '',
    route TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    client_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
    request_id TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT security_events_type_check
        CHECK (event_type IN ('auth.failure', 'ratelimit.reject')),
    CONSTRAINT security_events_route_check CHECK (char_length(route) <= 256)
);

-- ----------------------------------------------------------------------------
-- 7. 文件元数据（0006 + 0007 逻辑删除状态 + 0008 deleted_at）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS files (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    uploader_user_id UUID NOT NULL,
    file_name TEXT NOT NULL,
    object_key TEXT NOT NULL,
    sha256 CHAR(64) NOT NULL,
    size_bytes BIGINT NOT NULL,
    content_type TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT files_object_key_key UNIQUE (object_key),
    CONSTRAINT files_size_bytes_check CHECK (size_bytes >= 0),
    CONSTRAINT files_name_check CHECK (char_length(file_name) BETWEEN 1 AND 255),
    CONSTRAINT files_sha256_check CHECK (char_length(sha256) = 64)
);

-- ----------------------------------------------------------------------------
-- 8. 分片上传会话与分片记录（0009）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS upload_sessions (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    uploader_user_id UUID NOT NULL,
    file_name TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    chunk_size BIGINT NOT NULL,
    chunk_count INTEGER NOT NULL,
    expected_sha256 CHAR(64),
    status TEXT NOT NULL DEFAULT 'uploading',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    completed_file_id UUID,
    CONSTRAINT upload_sessions_size_bytes_check CHECK (size_bytes > 0),
    CONSTRAINT upload_sessions_chunk_size_check CHECK (chunk_size > 0),
    CONSTRAINT upload_sessions_chunk_count_check CHECK (chunk_count > 0),
    CONSTRAINT upload_sessions_status_check
        CHECK (status IN ('uploading', 'merging', 'completed', 'canceled', 'expired')),
    CONSTRAINT upload_sessions_name_check CHECK (char_length(file_name) BETWEEN 1 AND 255),
    CONSTRAINT upload_sessions_sha256_check
        CHECK (expected_sha256 IS NULL OR char_length(expected_sha256) = 64)
);

CREATE TABLE IF NOT EXISTS upload_parts (
    upload_id UUID NOT NULL,
    part_index INTEGER NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 CHAR(64) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT upload_parts_pkey PRIMARY KEY (upload_id, part_index),
    CONSTRAINT upload_parts_part_index_check CHECK (part_index >= 0),
    CONSTRAINT upload_parts_size_bytes_check CHECK (size_bytes > 0),
    CONSTRAINT upload_parts_sha256_check CHECK (char_length(sha256) = 64)
);

-- ----------------------------------------------------------------------------
-- 9. 任务与回执（0010）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS tasks (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    assignee_user_id UUID NOT NULL,
    creator_user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    due_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    version INTEGER NOT NULL DEFAULT 1,
    CONSTRAINT tasks_title_check CHECK (octet_length(title) BETWEEN 1 AND 200),
    CONSTRAINT tasks_description_check CHECK (octet_length(description) <= 4000),
    CONSTRAINT tasks_status_check
        CHECK (status IN ('pending', 'submitted', 'accepted', 'rejected', 'canceled')),
    CONSTRAINT tasks_version_check CHECK (version >= 1),
    CONSTRAINT tasks_tenant_id_unique UNIQUE (tenant_id, id)
);

CREATE TABLE IF NOT EXISTS task_receipts (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    task_id UUID NOT NULL,
    submitter_user_id UUID NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT task_receipts_content_check CHECK (octet_length(content) BETWEEN 1 AND 4000),
    CONSTRAINT task_receipts_task_fk FOREIGN KEY (tenant_id, task_id)
        REFERENCES tasks (tenant_id, id) ON DELETE CASCADE
);

-- ----------------------------------------------------------------------------
-- 10. 可靠事件中心 Outbox / Inbox 与 Webhook 入站去重（0011）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sys_event_outbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL DEFAULT 1,
    source_system TEXT NOT NULL,
    source_event_id TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    trace_id TEXT NOT NULL DEFAULT '',
    correlation_id TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    event_status TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    locked_until TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ,
    CONSTRAINT sys_event_outbox_status_check
        CHECK (event_status IN ('pending', 'delivering', 'delivered', 'failed', 'dead')),
    CONSTRAINT sys_event_outbox_version_check CHECK (event_version >= 1),
    CONSTRAINT sys_event_outbox_attempts_check CHECK (attempts >= 0),
    CONSTRAINT sys_event_outbox_payload_check CHECK (octet_length(payload::text) <= 65536),
    CONSTRAINT sys_event_outbox_source_unique UNIQUE (tenant_id, source_system, source_event_id)
);

CREATE TABLE IF NOT EXISTS sys_event_inbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    consumer_name TEXT NOT NULL,
    event_id TEXT NOT NULL,
    source_system TEXT NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    event_status TEXT NOT NULL DEFAULT 'received',
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    CONSTRAINT sys_event_inbox_status_check
        CHECK (event_status IN ('received', 'processed', 'failed')),
    CONSTRAINT sys_event_inbox_payload_check CHECK (octet_length(payload::text) <= 65536),
    CONSTRAINT sys_event_inbox_unique UNIQUE (tenant_id, consumer_name, event_id)
);

CREATE TABLE IF NOT EXISTS sys_webhook_inbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    provider TEXT NOT NULL,
    external_event_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL,
    nonce TEXT NOT NULL,
    payload JSONB NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    CONSTRAINT sys_webhook_inbox_version_check CHECK (event_version >= 1),
    CONSTRAINT sys_webhook_inbox_payload_check CHECK (octet_length(payload::text) <= 262144),
    CONSTRAINT sys_webhook_inbox_unique UNIQUE (tenant_id, provider, external_event_id)
);

-- ----------------------------------------------------------------------------
-- 11. 通知中心（0012）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS notifications (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    user_id UUID NOT NULL,
    category TEXT NOT NULL,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unread',
    source_event_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    read_at TIMESTAMPTZ,
    CONSTRAINT notifications_status_check CHECK (status IN ('unread', 'read')),
    CONSTRAINT notifications_category_check CHECK (octet_length(category) BETWEEN 1 AND 64),
    CONSTRAINT notifications_type_check CHECK (octet_length(type) BETWEEN 1 AND 128),
    CONSTRAINT notifications_title_check CHECK (octet_length(title) BETWEEN 1 AND 200),
    CONSTRAINT notifications_body_check CHECK (octet_length(body) <= 2000),
    CONSTRAINT notifications_source_event_id_check
        CHECK (octet_length(source_event_id) BETWEEN 1 AND 200),
    CONSTRAINT notifications_user_event_unique UNIQUE (tenant_id, user_id, source_event_id)
);

-- ----------------------------------------------------------------------------
-- 12. 注册申请（0013）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS registration_requests (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    username TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    submitted_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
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

-- ----------------------------------------------------------------------------
-- 13. 角色元数据（0016）
--    授权事实源仍是 casbin_rule；本表只存显示名、说明、排序、启用等元数据。
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    is_system BOOLEAN NOT NULL DEFAULT false,
    is_default BOOLEAN NOT NULL DEFAULT false,
    sort_order INTEGER NOT NULL DEFAULT 100,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT roles_name_check CHECK (name ~ '^[a-z0-9._-]{1,64}$'),
    CONSTRAINT roles_display_name_check CHECK (octet_length(display_name) <= 128),
    CONSTRAINT roles_description_check CHECK (octet_length(description) <= 500),
    CONSTRAINT roles_sort_order_check CHECK (sort_order BETWEEN 0 AND 100000)
);

-- ----------------------------------------------------------------------------
-- 14. 功能点清单（0016 + 0018 共 40 条，见 07_seed_data.sql）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS permission_catalog (
    id BIGSERIAL PRIMARY KEY,
    object TEXT NOT NULL,
    action TEXT NOT NULL,
    module TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    is_sensitive BOOLEAN NOT NULL DEFAULT false,
    enabled BOOLEAN NOT NULL DEFAULT true,
    sort_order INTEGER NOT NULL DEFAULT 100,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT permission_catalog_object_check
        CHECK (object ~ '^/[a-zA-Z0-9/_.:*-]{1,255}$'),
    CONSTRAINT permission_catalog_action_check
        CHECK (action IN ('GET', 'POST', 'PUT', 'DELETE', 'PATCH')),
    CONSTRAINT permission_catalog_module_check CHECK (octet_length(module) <= 64),
    CONSTRAINT permission_catalog_label_check CHECK (octet_length(label) <= 128),
    CONSTRAINT permission_catalog_description_check CHECK (octet_length(description) <= 500),
    CONSTRAINT permission_catalog_sort_check CHECK (sort_order BETWEEN 0 AND 100000),
    CONSTRAINT permission_catalog_unique UNIQUE (object, action)
);

-- ----------------------------------------------------------------------------
-- 15. 用户谷歌验证码状态（0018）
--    totp_secret_enc / pending_secret_enc 是 AES-256-GCM 密文（nonce || ciphertext）；
--    recovery_codes 只存 SHA-256 摘要；明文密钥与恢复码只在生成响应里返回一次。
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS user_mfa (
    user_id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    totp_secret_enc BYTEA,
    pending_secret_enc BYTEA,
    pending_created_at TIMESTAMPTZ,
    enabled BOOLEAN NOT NULL DEFAULT false,
    confirmed_at TIMESTAMPTZ,
    last_verified_at TIMESTAMPTZ,
    last_login_step BIGINT NOT NULL DEFAULT 0,
    last_challenge_jti TEXT NOT NULL DEFAULT '',
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    recovery_codes JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT user_mfa_enabled_check
        CHECK (enabled = false OR totp_secret_enc IS NOT NULL),
    CONSTRAINT user_mfa_failed_check
        CHECK (failed_attempts >= 0 AND failed_attempts <= 1000000),
    CONSTRAINT user_mfa_step_check CHECK (last_login_step >= 0),
    CONSTRAINT user_mfa_jti_check CHECK (octet_length(last_challenge_jti) <= 128),
    CONSTRAINT user_mfa_recovery_check CHECK (jsonb_typeof(recovery_codes) = 'array')
);

-- ----------------------------------------------------------------------------
-- 15b. MFA 已用挑战票据（0020）
--    登录二步成功后写入；同一 jti 不可再次换取 JWT。last_challenge_jti 仅作诊断冗余。
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS user_mfa_challenge_jtis (
    user_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    jti TEXT NOT NULL,
    used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, jti),
    CONSTRAINT user_mfa_challenge_jtis_jti_check
        CHECK (octet_length(jti) >= 8 AND octet_length(jti) <= 128)
);

-- ----------------------------------------------------------------------------
-- 16. 其它平台授权登录目录（0018，只存元数据，不含任何秘密）
-- ----------------------------------------------------------------------------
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

-- ----------------------------------------------------------------------------
-- 17. 用户与其它平台账号的绑定关系及外部资料快照（0018）
--    credential_ref 只是密钥管理系统中的引用，本表绝不存 access_token / refresh_token 明文。
-- ----------------------------------------------------------------------------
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
    profile JSONB NOT NULL DEFAULT '{}'::jsonb,
    scopes TEXT NOT NULL DEFAULT '',
    credential_ref TEXT NOT NULL DEFAULT '',
    token_expires_at TIMESTAMPTZ,
    linked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT user_external_provider_user_check
        CHECK (octet_length(provider_user_id) BETWEEN 1 AND 255),
    CONSTRAINT user_external_status_check CHECK (status IN ('active', 'revoked')),
    CONSTRAINT user_external_profile_check
        CHECK (jsonb_typeof(profile) = 'object' AND octet_length(profile::text) <= 65536),
    CONSTRAINT user_external_email_check
        CHECK (octet_length(email) <= 254 AND email !~ '[\r\n]'),
    CONSTRAINT user_external_credential_check
        CHECK (octet_length(credential_ref) <= 255 AND credential_ref !~ '[\r\n]')
);

-- ----------------------------------------------------------------------------
-- 表与关键字段注释：让结构自带说明，便于 DBA 与审计直接查询
-- ----------------------------------------------------------------------------
COMMENT ON TABLE schema_migrations IS '迁移版本台账：version + SHA-256 checksum，由 aggrelay-migrate 维护';
COMMENT ON TABLE users IS '统一用户实体：平台用户与代理/客户/下游共用，subject_type 只作分类';
COMMENT ON COLUMN users.subject_type IS '主体类型：platform/agent/customer/downstream；角色只描述权限，不描述是谁';
COMMENT ON COLUMN users.profile IS '主体类型特有扩展属性，JSONB 对象，GIN 索引支持检索';
COMMENT ON COLUMN users.parent_user_id IS '代理/下游的上级归属，同租户校验由应用层强制';
COMMENT ON COLUMN users.password_hash IS '密码哈希，任何视图、审计与接口响应均不得暴露';
COMMENT ON TABLE casbin_rule IS '授权唯一事实源：p 为策略，g 为用户角色绑定，均为租户维度';
COMMENT ON TABLE roles IS '角色元数据（显示名/说明/排序/启用），授权事实源仍是 casbin_rule';
COMMENT ON TABLE permission_catalog IS '功能点清单（可配置元数据），enabled 不是授权开关';
COMMENT ON TABLE audit_logs IS '设置变更审计，before_data/after_data 为脱敏快照';
COMMENT ON TABLE user_mfa IS '用户 TOTP 状态：密钥 AES-256-GCM 密文、恢复码 SHA-256 摘要';
COMMENT ON COLUMN user_mfa.totp_secret_enc IS 'AES-256-GCM 密文（nonce||ciphertext），绝不输出明文';
COMMENT ON COLUMN user_mfa.last_challenge_jti IS '最近一次已消费挑战票据（诊断冗余）；权威去重在 user_mfa_challenge_jtis';
COMMENT ON TABLE user_mfa_challenge_jtis IS 'MFA 登录挑战 jti 已用表：全量记录已消费票据，防止旧票重放';
COMMENT ON TABLE external_identity_providers IS '第三方平台目录，端点为示例域，client_secret 由环境变量注入';
COMMENT ON TABLE user_external_identities IS '用户与第三方账号绑定关系及公开资料快照';
COMMENT ON COLUMN user_external_identities.credential_ref IS '令牌在密钥管理系统中的引用，不存令牌明文';

COMMIT;
