-- ============================================================================
-- Aggrelay 标准平台全量基线 · 02 创建表与字段
-- 目标 PostgreSQL 16 / UTF-8 / UTC。
--
-- 【事实源】deploy/migrations/0001~0024 的「最终态」合并，不是历史重放：
--   · 0007 先建 files_status_check('active') 再改成 ('active','deleted')，此处直接采用最终值；
--   · 0008 新增 files.deleted_at，0016 新增 users 11 列 / audit_logs 5 列 / casbin_rule 1 列，
--     0018 新增 users 4 列，0022 新增 users.security_epoch，全部合并到对应 CREATE TABLE 中。
-- 【约束分工】表内主键 / 唯一 / CHECK 在本文件；迁移中通过 ALTER TABLE ADD CONSTRAINT 追加的
--   24 个具名约束与跨表外键统一放在 03_创建约束.sql，避免重复与顺序依赖。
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
-- 2. 用户主表（0001 基础 + 0016 详细设置 + 0018 主体类型与扩展 + 0022 安全纪元）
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
    -- 安全纪元从 1 起；禁用、改密、强制重置 MFA、生命周期收紧时递增，使旧 JWT 立即失效。
    security_epoch BIGINT NOT NULL DEFAULT 1,
    -- 阶段 9：主体类型与扩展属性
    subject_type TEXT NOT NULL DEFAULT 'platform',
    parent_user_id UUID,
    external_ref TEXT NOT NULL DEFAULT '',
    profile JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- 0027：生命周期元数据（不覆盖 status；locked_until 仍是临时登录锁）
    status_reason TEXT NOT NULL DEFAULT '',
    status_remark TEXT NOT NULL DEFAULT '',
    status_until TIMESTAMPTZ,
    status_changed_at TIMESTAMPTZ,
    status_changed_by UUID,
    close_requested_at TIMESTAMPTZ,
    close_requested_by UUID,
    CONSTRAINT users_status_check CHECK (status IN (
        'active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked'
    ))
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
-- 4b. Casbin 多实例策略版本（0021，固定单行 id=1）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS casbin_policy_version (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO casbin_policy_version (id, version)
VALUES (1, 1)
ON CONFLICT (id) DO NOTHING;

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
-- 14. 功能点清单（0016 + 0018 共 40 条，见 07_初始化数据.sql）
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
    code TEXT NOT NULL DEFAULT '',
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
    CONSTRAINT permission_catalog_code_check
        CHECK (code = '' OR code ~ '^[a-z][a-z0-9_.:-]{1,127}$'),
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
-- 平台化：模块目录与生产版本清单（0023）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS platform_modules (
    code            TEXT        PRIMARY KEY,
    name            TEXT        NOT NULL,
    description     TEXT        NOT NULL DEFAULT '',
    latest_version  TEXT        NOT NULL,
    feature_key     TEXT        NOT NULL DEFAULT '',
    is_core         BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT platform_modules_code_check CHECK (code ~ '^[a-z][a-z0-9_.]{1,63}$'),
    CONSTRAINT platform_modules_name_check CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT platform_modules_version_check CHECK (octet_length(latest_version) BETWEEN 1 AND 32),
    CONSTRAINT platform_modules_feature_key_check CHECK (octet_length(feature_key) <= 64)
);

CREATE TABLE IF NOT EXISTS platform_module_dependencies (
    module_code      TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE CASCADE,
    depends_on_code  TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (module_code, depends_on_code),
    CONSTRAINT platform_module_dependencies_no_self CHECK (module_code <> depends_on_code)
);

CREATE TABLE IF NOT EXISTS platform_releases (
    code            TEXT        PRIMARY KEY,
    name            TEXT        NOT NULL,
    core_version    TEXT        NOT NULL DEFAULT '',
    status          TEXT        NOT NULL DEFAULT 'draft',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at    TIMESTAMPTZ,
    created_by      UUID,
    CONSTRAINT platform_releases_name_check CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT platform_releases_status_check CHECK (status IN ('draft', 'published', 'retired'))
);

CREATE TABLE IF NOT EXISTS platform_release_items (
    release_code    TEXT        NOT NULL REFERENCES platform_releases(code) ON DELETE CASCADE,
    module_code     TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE RESTRICT,
    module_version  TEXT        NOT NULL,
    PRIMARY KEY (release_code, module_code),
    CONSTRAINT platform_release_items_version_check CHECK (octet_length(module_version) BETWEEN 1 AND 32)
);

-- ----------------------------------------------------------------------------
-- V2.0：系统设置 / 定时任务 / 开放 API（0026）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS system_settings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    setting_key TEXT NOT NULL,
    setting_value TEXT NOT NULL DEFAULT '',
    value_type TEXT NOT NULL DEFAULT 'string',
    description TEXT NOT NULL DEFAULT '',
    is_public BOOLEAN NOT NULL DEFAULT false,
    updated_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT system_settings_key_check CHECK (setting_key ~ '^[a-z][a-z0-9_.]{1,63}$'),
    CONSTRAINT system_settings_type_check CHECK (value_type IN ('string', 'number', 'boolean', 'json')),
    CONSTRAINT system_settings_value_len CHECK (octet_length(setting_value) <= 8192),
    CONSTRAINT system_settings_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT system_settings_tenant_key_uniq UNIQUE (tenant_id, setting_key)
);

CREATE TABLE IF NOT EXISTS scheduler_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID,
    module_code TEXT NOT NULL DEFAULT 'system.scheduler',
    job_key TEXT NOT NULL,
    name TEXT NOT NULL,
    cron_expr TEXT NOT NULL,
    handler_key TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    timeout_seconds INTEGER NOT NULL DEFAULT 60,
    max_retries INTEGER NOT NULL DEFAULT 0,
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT scheduler_jobs_key_check CHECK (job_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT scheduler_jobs_handler_check CHECK (handler_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT scheduler_jobs_name_len CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT scheduler_jobs_cron_len CHECK (octet_length(cron_expr) BETWEEN 1 AND 128),
    CONSTRAINT scheduler_jobs_timeout_check CHECK (timeout_seconds BETWEEN 1 AND 86400),
    CONSTRAINT scheduler_jobs_retries_check CHECK (max_retries BETWEEN 0 AND 20),
    CONSTRAINT scheduler_jobs_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT scheduler_jobs_key_uniq UNIQUE (job_key)
);

CREATE TABLE IF NOT EXISTS scheduler_job_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id UUID NOT NULL REFERENCES scheduler_jobs(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'running',
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    attempt INTEGER NOT NULL DEFAULT 1,
    node_id TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    CONSTRAINT scheduler_job_runs_status_check
        CHECK (status IN ('running', 'success', 'failed', 'timeout', 'canceled')),
    CONSTRAINT scheduler_job_runs_attempt_check CHECK (attempt BETWEEN 1 AND 100),
    CONSTRAINT scheduler_job_runs_error_len CHECK (octet_length(error_message) <= 4000)
);

CREATE TABLE IF NOT EXISTS api_endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_key TEXT NOT NULL,
    name TEXT NOT NULL,
    method TEXT NOT NULL DEFAULT 'POST',
    auth_type TEXT NOT NULL DEFAULT 'api_key',
    handler_key TEXT NOT NULL,
    rate_limit_per_minute INTEGER NOT NULL DEFAULT 60,
    enabled BOOLEAN NOT NULL DEFAULT false,
    expires_at TIMESTAMPTZ,
    ip_allowlist TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT api_endpoints_key_check CHECK (endpoint_key ~ '^[a-z][a-z0-9_-]{1,63}$'),
    CONSTRAINT api_endpoints_method_check CHECK (method IN ('GET', 'POST', 'PUT', 'DELETE')),
    CONSTRAINT api_endpoints_auth_check CHECK (auth_type IN ('api_key', 'hmac', 'none')),
    CONSTRAINT api_endpoints_handler_check CHECK (handler_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT api_endpoints_name_len CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT api_endpoints_rate_check CHECK (rate_limit_per_minute BETWEEN 1 AND 100000),
    CONSTRAINT api_endpoints_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT api_endpoints_tenant_key_uniq UNIQUE (tenant_id, endpoint_key)
);

CREATE TABLE IF NOT EXISTS api_endpoint_keys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_id UUID NOT NULL REFERENCES api_endpoints(id) ON DELETE CASCADE,
    key_id TEXT NOT NULL,
    secret_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    expires_at TIMESTAMPTZ,
    owner_user_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    CONSTRAINT api_endpoint_keys_key_id_check CHECK (octet_length(key_id) BETWEEN 8 AND 64),
    CONSTRAINT api_endpoint_keys_status_check CHECK (status IN ('active', 'revoked')),
    CONSTRAINT api_endpoint_keys_uniq UNIQUE (key_id)
);

CREATE TABLE IF NOT EXISTS api_endpoint_request_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_id UUID NOT NULL,
    request_id TEXT NOT NULL DEFAULT '',
    client_ip INET,
    status_code INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT 'accepted',
    reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT api_endpoint_logs_result_check
        CHECK (result IN ('accepted', 'rejected', 'error')),
    CONSTRAINT api_endpoint_logs_reason_len CHECK (octet_length(reason) <= 500)
);

-- ----------------------------------------------------------------------------
-- 0027：用户生命周期状态变更流水（追加写，禁止 UPDATE/DELETE）
-- ----------------------------------------------------------------------------
-- ----------------------------------------------------------------------------
-- 0032：资源动态匹配调度日志
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS resource_schedule_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile TEXT NOT NULL,
    direction TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    trigger_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
    before_alloc JSONB NOT NULL DEFAULT '{}'::jsonb,
    after_alloc JSONB NOT NULL DEFAULT '{}'::jsonb,
    applied JSONB NOT NULL DEFAULT '[]'::jsonb,
    effect JSONB NOT NULL DEFAULT '{}'::jsonb,
    rolled_back BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT resource_schedule_logs_profile_len CHECK (octet_length(profile) BETWEEN 1 AND 64),
    CONSTRAINT resource_schedule_logs_direction_len CHECK (octet_length(direction) BETWEEN 1 AND 64),
    CONSTRAINT resource_schedule_logs_reason_len CHECK (octet_length(reason) <= 500)
);

-- ----------------------------------------------------------------------------
-- 0034：Telegram 操作通知配置、规则与投递记录
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS telegram_settings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    bot_token_enc BYTEA,
    chat_id TEXT NOT NULL DEFAULT '',
    api_base TEXT NOT NULL DEFAULT 'https://api.telegram.org',
    parse_mode TEXT NOT NULL DEFAULT '',
    message_thread_id TEXT NOT NULL DEFAULT '',
    notify_login BOOLEAN NOT NULL DEFAULT true,
    notify_user BOOLEAN NOT NULL DEFAULT true,
    notify_authz BOOLEAN NOT NULL DEFAULT true,
    notify_lifecycle BOOLEAN NOT NULL DEFAULT true,
    notify_task BOOLEAN NOT NULL DEFAULT true,
    notify_file BOOLEAN NOT NULL DEFAULT true,
    notify_security BOOLEAN NOT NULL DEFAULT true,
    notify_other BOOLEAN NOT NULL DEFAULT true,
    include_success BOOLEAN NOT NULL DEFAULT true,
    include_failure BOOLEAN NOT NULL DEFAULT true,
    revision BIGINT NOT NULL DEFAULT 1,
    updated_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_settings_tenant_uniq UNIQUE (tenant_id),
    CONSTRAINT telegram_settings_chat_len CHECK (octet_length(chat_id) <= 64),
    CONSTRAINT telegram_settings_api_len CHECK (octet_length(api_base) BETWEEN 8 AND 256),
    CONSTRAINT telegram_settings_parse_check CHECK (parse_mode IN ('', 'HTML', 'Markdown', 'MarkdownV2')),
    CONSTRAINT telegram_settings_thread_len CHECK (octet_length(message_thread_id) <= 32),
    CONSTRAINT telegram_settings_revision_check CHECK (revision >= 1)
);

CREATE TABLE IF NOT EXISTS telegram_notify_rules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    event_key TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_notify_rules_event_len CHECK (octet_length(event_key) BETWEEN 1 AND 128),
    CONSTRAINT telegram_notify_rules_label_len CHECK (octet_length(label) <= 128),
    CONSTRAINT telegram_notify_rules_uniq UNIQUE (tenant_id, event_key)
);

CREATE TABLE IF NOT EXISTS telegram_delivery_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    event_key TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'success',
    detail TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_delivery_logs_status_check CHECK (status IN ('success', 'failed', 'skipped')),
    CONSTRAINT telegram_delivery_logs_event_len CHECK (octet_length(event_key) <= 128),
    CONSTRAINT telegram_delivery_logs_detail_len CHECK (octet_length(detail) <= 500)
);

CREATE TABLE IF NOT EXISTS login_ip_locks (
    tenant_id UUID NOT NULL,
    client_ip INET NOT NULL,
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, client_ip),
    CONSTRAINT login_ip_locks_failed_check CHECK (failed_login_attempts >= 0)
);

COMMENT ON TABLE login_ip_locks IS '不存在用户连续登录失败后的来源 IP 临时锁定';
COMMENT ON COLUMN login_ip_locks.tenant_id IS '租户 UUID';
COMMENT ON COLUMN login_ip_locks.client_ip IS '登录来源地址';
COMMENT ON COLUMN login_ip_locks.failed_login_attempts IS '连续失败次数';
COMMENT ON COLUMN login_ip_locks.locked_until IS '临时锁定截止时间';

CREATE TABLE IF NOT EXISTS user_status_logs (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    user_id UUID NOT NULL,
    from_status TEXT NOT NULL,
    to_status TEXT NOT NULL,
    operation TEXT NOT NULL,
    operator_id UUID,
    operator_username TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    remark TEXT NOT NULL DEFAULT '',
    client_ip INET,
    request_id TEXT NOT NULL DEFAULT '',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT user_status_logs_from_check
        CHECK (from_status IN ('active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked')),
    CONSTRAINT user_status_logs_to_check
        CHECK (to_status IN ('active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked')),
    CONSTRAINT user_status_logs_operation_check
        CHECK (operation IN (
            'freeze', 'unfreeze', 'disable', 'restore', 'lock',
            'close_request', 'close_cancel', 'close_confirm', 'restore_closed'
        )),
    CONSTRAINT user_status_logs_reason_len CHECK (octet_length(reason) <= 500),
    CONSTRAINT user_status_logs_remark_len CHECK (octet_length(remark) <= 2000),
    CONSTRAINT user_status_logs_operator_len CHECK (octet_length(operator_username) <= 128),
    CONSTRAINT user_status_logs_request_len CHECK (octet_length(request_id) <= 128),
    CONSTRAINT user_status_logs_metadata_check
        CHECK (jsonb_typeof(metadata) = 'object' AND octet_length(metadata::text) <= 65536)
);

-- ----------------------------------------------------------------------------
-- 表与字段中文注释（详细）：DBA 可用 \d+ 表名 直接查看
-- ----------------------------------------------------------------------------
COMMENT ON TABLE schema_migrations IS '迁移版本台账：记录已应用的 deploy/migrations 版本号与文件 SHA-256，供 aggrelay-migrate 跳过已执行脚本';
COMMENT ON COLUMN schema_migrations.version IS '迁移版本名，等于迁移文件名去掉 .sql（如 0024_role_model_super_admin）';
COMMENT ON COLUMN schema_migrations.checksum IS '迁移文件内容的 SHA-256 十六进制摘要，长度固定 64';
COMMENT ON COLUMN schema_migrations.applied_at IS '该版本首次成功应用的 UTC 时间';

COMMENT ON TABLE tenants IS '租户（组织）登记表：多租户隔离的根实体；业务表均带 tenant_id';
COMMENT ON COLUMN tenants.id IS '租户主键 UUID';
COMMENT ON COLUMN tenants.slug IS '租户短标识（URL/配置用），同库唯一（大小写不敏感）';
COMMENT ON COLUMN tenants.name IS '租户显示名称';
COMMENT ON COLUMN tenants.status IS '租户状态：active=启用，disabled=停用';
COMMENT ON COLUMN tenants.created_at IS '创建时间（UTC）';
COMMENT ON COLUMN tenants.updated_at IS '最后更新时间（UTC），由触发器自动维护';

COMMENT ON TABLE users IS '统一用户实体表：平台用户与代理/客户/下游共用；角色只描述权限，不描述是谁';
COMMENT ON COLUMN users.id IS '用户主键 UUID';
COMMENT ON COLUMN users.tenant_id IS '所属租户 UUID（应用层强制过滤，本基线不建到 tenants 的外键）';
COMMENT ON COLUMN users.username IS '登录用户名；同租户在未删除范围内唯一';
COMMENT ON COLUMN users.password_hash IS 'Argon2id 密码哈希；任何视图/接口/审计不得暴露';
COMMENT ON COLUMN users.status IS '账号生命周期：active/pending/frozen/disabled/closing/closed/locked';
COMMENT ON COLUMN users.status_reason IS '当前状态原因（对外可脱敏）';
COMMENT ON COLUMN users.status_remark IS '当前状态内部备注';
COMMENT ON COLUMN users.status_until IS '冻结等状态的到期时间；不同于 locked_until';
COMMENT ON COLUMN users.status_changed_at IS '最近一次生命周期变更时间';
COMMENT ON COLUMN users.status_changed_by IS '最近一次生命周期变更操作人';
COMMENT ON COLUMN users.close_requested_at IS '进入注销中的时间';
COMMENT ON COLUMN users.close_requested_by IS '提交注销的操作人';
COMMENT ON TABLE user_status_logs IS '用户生命周期状态变更流水；禁止业务侧修改或删除';
COMMENT ON COLUMN users.created_at IS '创建时间（UTC）';
COMMENT ON COLUMN users.updated_at IS '最后更新时间（UTC）';
COMMENT ON COLUMN users.deleted_at IS '软删除时间；非空表示逻辑删除';
COMMENT ON COLUMN users.display_name IS '显示名（可空串）';
COMMENT ON COLUMN users.email IS '邮箱（可空串；非空时有表达式索引）';
COMMENT ON COLUMN users.phone IS '手机号（可空串）';
COMMENT ON COLUMN users.locale IS '界面语言，默认 zh-CN';
COMMENT ON COLUMN users.timezone IS '用户时区，默认 UTC';
COMMENT ON COLUMN users.notes IS '管理员备注';
COMMENT ON COLUMN users.last_login_at IS '最近成功登录时间';
COMMENT ON COLUMN users.password_changed_at IS '最近改密时间';
COMMENT ON COLUMN users.must_change_password IS '是否强制下次登录改密';
COMMENT ON COLUMN users.failed_login_attempts IS '连续登录失败次数';
COMMENT ON COLUMN users.locked_until IS '锁定截止时间；未到点前拒绝登录';
COMMENT ON COLUMN users.security_epoch IS 'JWT 安全纪元，从 1 起；改密/禁用/重置 MFA 时递增使旧令牌失效';
COMMENT ON COLUMN users.subject_type IS '主体类型：platform/agent/customer/downstream';
COMMENT ON COLUMN users.parent_user_id IS '上级用户（代理/下游归属），同租户由应用层校验';
COMMENT ON COLUMN users.external_ref IS '外部业务编号（商户号等）';
COMMENT ON COLUMN users.profile IS '扩展属性 JSONB 对象，GIN 索引支持检索';

COMMENT ON TABLE audit_logs IS '设置与授权变更审计表：记录操作者、目标与 before/after 脱敏快照';
COMMENT ON COLUMN audit_logs.id IS '审计记录主键 UUID';
COMMENT ON COLUMN audit_logs.tenant_id IS '租户 UUID';
COMMENT ON COLUMN audit_logs.user_id IS '操作者用户 UUID（可空，表示系统）';
COMMENT ON COLUMN audit_logs.action IS '动作编码，如 admin.user.password';
COMMENT ON COLUMN audit_logs.resource IS '资源类型说明';
COMMENT ON COLUMN audit_logs.result IS '结果：success/failure';
COMMENT ON COLUMN audit_logs.reason IS '原因或附加说明';
COMMENT ON COLUMN audit_logs.client_ip IS '客户端 IP';
COMMENT ON COLUMN audit_logs.user_agent IS '客户端 User-Agent';
COMMENT ON COLUMN audit_logs.request_id IS '请求关联 ID（便于与应用日志对齐）';
COMMENT ON COLUMN audit_logs.created_at IS '记录时间（UTC）';
COMMENT ON COLUMN audit_logs.actor_username IS '操作者用户名快照';
COMMENT ON COLUMN audit_logs.target_type IS '目标类型，如 user/role';
COMMENT ON COLUMN audit_logs.target_id IS '目标标识';
COMMENT ON COLUMN audit_logs.before_data IS '变更前脱敏 JSON 快照（禁止含密码/密钥明文）';
COMMENT ON COLUMN audit_logs.after_data IS '变更后脱敏 JSON 快照';

COMMENT ON TABLE casbin_rule IS '授权唯一事实源：p=角色权限策略，g=用户角色绑定；均按租户隔离';
COMMENT ON COLUMN casbin_rule.id IS '自增主键';
COMMENT ON COLUMN casbin_rule.ptype IS '规则类型：p 或 g';
COMMENT ON COLUMN casbin_rule.v0 IS 'p=角色名；g=用户 UUID';
COMMENT ON COLUMN casbin_rule.v1 IS 'p=租户 UUID；g=角色名';
COMMENT ON COLUMN casbin_rule.v2 IS 'p=对象路径（如 /api/v1/users）；g=租户 UUID';
COMMENT ON COLUMN casbin_rule.v3 IS 'p=HTTP 动作（GET/POST/PUT/DELETE）；g 未用';
COMMENT ON COLUMN casbin_rule.v4 IS '预留列';
COMMENT ON COLUMN casbin_rule.v5 IS '预留列';
COMMENT ON COLUMN casbin_rule.created_at IS '创建时间';
COMMENT ON COLUMN casbin_rule.updated_at IS '更新时间';

COMMENT ON TABLE casbin_policy_version IS 'Casbin 多实例策略版本：固定单行 id=1，策略变更时递增以触发重载';
COMMENT ON COLUMN casbin_policy_version.id IS '固定为 1 的单行主键';
COMMENT ON COLUMN casbin_policy_version.version IS '策略版本号，变更授权时 +1';
COMMENT ON COLUMN casbin_policy_version.updated_at IS '版本更新时间';

COMMENT ON TABLE idempotency_keys IS '写接口幂等键表：同键同内容重放首次响应，同键不同内容返回冲突';
COMMENT ON COLUMN idempotency_keys.id IS '主键 UUID';
COMMENT ON COLUMN idempotency_keys.tenant_id IS '租户 UUID';
COMMENT ON COLUMN idempotency_keys.scope IS '幂等作用域（通常含路由）';
COMMENT ON COLUMN idempotency_keys.idempotency_key IS '客户端幂等键';
COMMENT ON COLUMN idempotency_keys.request_hash IS '请求体 SHA-256（64 位十六进制）';
COMMENT ON COLUMN idempotency_keys.status IS 'in_progress/completed';
COMMENT ON COLUMN idempotency_keys.response_status IS '缓存的 HTTP 状态码';
COMMENT ON COLUMN idempotency_keys.response_content_type IS '缓存响应 Content-Type';
COMMENT ON COLUMN idempotency_keys.response_body IS '缓存响应体';
COMMENT ON COLUMN idempotency_keys.created_at IS '创建时间';
COMMENT ON COLUMN idempotency_keys.completed_at IS '完成时间';
COMMENT ON COLUMN idempotency_keys.expires_at IS '过期时间，供清理任务使用';

COMMENT ON TABLE security_events IS '安全事件表：登录失败、限流拒绝等，供风控与审计查询';
COMMENT ON COLUMN security_events.id IS '主键 UUID';
COMMENT ON COLUMN security_events.tenant_id IS '租户 UUID（可空）';
COMMENT ON COLUMN security_events.user_id IS '相关用户 UUID（可空）';
COMMENT ON COLUMN security_events.event_type IS '事件类型：auth.failure / ratelimit.reject';
COMMENT ON COLUMN security_events.method IS 'HTTP 方法';
COMMENT ON COLUMN security_events.route IS '路由路径';
COMMENT ON COLUMN security_events.reason IS '原因说明';
COMMENT ON COLUMN security_events.client_ip IS '客户端 IP';
COMMENT ON COLUMN security_events.user_agent IS 'User-Agent';
COMMENT ON COLUMN security_events.request_id IS '请求关联 ID';
COMMENT ON COLUMN security_events.created_at IS '事件时间';
COMMENT ON COLUMN security_events.CHECK IS 'security_events.CHECK 字段';

COMMENT ON TABLE files IS '文件元数据表：对象键由服务端生成；支持逻辑删除';
COMMENT ON COLUMN files.id IS '文件主键 UUID';
COMMENT ON COLUMN files.tenant_id IS '租户 UUID';
COMMENT ON COLUMN files.uploader_user_id IS '上传者用户 UUID';
COMMENT ON COLUMN files.file_name IS '展示用文件名（非对象键）';
COMMENT ON COLUMN files.object_key IS '存储对象键，全局唯一';
COMMENT ON COLUMN files.sha256 IS '内容 SHA-256';
COMMENT ON COLUMN files.size_bytes IS '字节大小';
COMMENT ON COLUMN files.content_type IS 'MIME 类型';
COMMENT ON COLUMN files.status IS 'active/deleted';
COMMENT ON COLUMN files.created_at IS '创建时间';
COMMENT ON COLUMN files.deleted_at IS '逻辑删除时间';

COMMENT ON TABLE upload_sessions IS '大文件分片上传会话：状态权威在库，分片落盘后合并';
COMMENT ON COLUMN upload_sessions.id IS '会话 UUID';
COMMENT ON COLUMN upload_sessions.tenant_id IS '租户 UUID';
COMMENT ON COLUMN upload_sessions.uploader_user_id IS '上传者 UUID';
COMMENT ON COLUMN upload_sessions.file_name IS '展示文件名';
COMMENT ON COLUMN upload_sessions.content_type IS 'MIME 类型';
COMMENT ON COLUMN upload_sessions.size_bytes IS '完整文件预期大小';
COMMENT ON COLUMN upload_sessions.chunk_size IS '分片大小（字节）';
COMMENT ON COLUMN upload_sessions.chunk_count IS '分片总数';
COMMENT ON COLUMN upload_sessions.expected_sha256 IS '可选的完整内容摘要';
COMMENT ON COLUMN upload_sessions.status IS 'uploading/merging/completed/canceled/expired';
COMMENT ON COLUMN upload_sessions.created_at IS '创建时间';
COMMENT ON COLUMN upload_sessions.updated_at IS '更新时间';
COMMENT ON COLUMN upload_sessions.expires_at IS '过期时间';
COMMENT ON COLUMN upload_sessions.completed_file_id IS '合并完成后的 files.id';
COMMENT ON COLUMN upload_sessions.CHECK IS 'upload_sessions.CHECK 字段';
COMMENT ON COLUMN upload_sessions.CHECK IS 'upload_sessions.CHECK 字段';

COMMENT ON TABLE upload_parts IS '分片上传分片记录：按 upload_id + part_index 唯一';
COMMENT ON COLUMN upload_parts.upload_id IS '所属上传会话 UUID';
COMMENT ON COLUMN upload_parts.part_index IS '分片序号（从 0 起）';
COMMENT ON COLUMN upload_parts.size_bytes IS '本分片字节数';
COMMENT ON COLUMN upload_parts.sha256 IS '本分片内容摘要';
COMMENT ON COLUMN upload_parts.created_at IS '写入时间';

COMMENT ON TABLE tasks IS '任务中心：派发、回执、验收/驳回/取消的状态机主表';
COMMENT ON COLUMN tasks.id IS '任务 UUID';
COMMENT ON COLUMN tasks.tenant_id IS '租户 UUID';
COMMENT ON COLUMN tasks.title IS '标题';
COMMENT ON COLUMN tasks.description IS '描述';
COMMENT ON COLUMN tasks.assignee_user_id IS '负责人用户 UUID';
COMMENT ON COLUMN tasks.creator_user_id IS '创建人用户 UUID';
COMMENT ON COLUMN tasks.status IS 'pending/submitted/accepted/rejected/canceled';
COMMENT ON COLUMN tasks.due_at IS '截止时间';
COMMENT ON COLUMN tasks.created_at IS '创建时间';
COMMENT ON COLUMN tasks.updated_at IS '更新时间';
COMMENT ON COLUMN tasks.version IS '乐观锁版本号';
COMMENT ON COLUMN tasks.CHECK IS 'tasks.CHECK 字段';

COMMENT ON TABLE task_receipts IS '任务回执表：负责人提交的执行说明';
COMMENT ON COLUMN task_receipts.id IS '回执 UUID';
COMMENT ON COLUMN task_receipts.tenant_id IS '租户 UUID';
COMMENT ON COLUMN task_receipts.task_id IS '所属任务 UUID';
COMMENT ON COLUMN task_receipts.submitter_user_id IS '提交人 UUID';
COMMENT ON COLUMN task_receipts.content IS '回执正文';
COMMENT ON COLUMN task_receipts.created_at IS '提交时间';
COMMENT ON COLUMN task_receipts.REFERENCES IS 'task_receipts.REFERENCES 字段';

COMMENT ON TABLE sys_event_outbox IS '可靠事件 Outbox：本进程产生的待投递事件';
COMMENT ON COLUMN sys_event_outbox.id IS '事件 UUID';
COMMENT ON COLUMN sys_event_outbox.tenant_id IS '租户 UUID';
COMMENT ON COLUMN sys_event_outbox.event_type IS '事件类型名';
COMMENT ON COLUMN sys_event_outbox.event_version IS '事件模式版本';
COMMENT ON COLUMN sys_event_outbox.source_system IS '来源系统标识';
COMMENT ON COLUMN sys_event_outbox.source_event_id IS '来源侧事件 ID（租户内与系统联合唯一）';
COMMENT ON COLUMN sys_event_outbox.aggregate_type IS '聚合根类型';
COMMENT ON COLUMN sys_event_outbox.aggregate_id IS '聚合根 ID';
COMMENT ON COLUMN sys_event_outbox.trace_id IS '链路追踪 ID';
COMMENT ON COLUMN sys_event_outbox.correlation_id IS '业务关联 ID';
COMMENT ON COLUMN sys_event_outbox.payload IS '事件载荷 JSONB';
COMMENT ON COLUMN sys_event_outbox.event_status IS 'pending/delivering/delivered/failed/dead';
COMMENT ON COLUMN sys_event_outbox.attempts IS '投递尝试次数';
COMMENT ON COLUMN sys_event_outbox.available_at IS '下次可投递时间';
COMMENT ON COLUMN sys_event_outbox.locked_until IS '投递锁截止时间';
COMMENT ON COLUMN sys_event_outbox.last_error IS '最近一次错误信息';
COMMENT ON COLUMN sys_event_outbox.occurred_at IS '业务发生时间';
COMMENT ON COLUMN sys_event_outbox.created_at IS '入队时间';
COMMENT ON COLUMN sys_event_outbox.delivered_at IS '成功投递时间';
COMMENT ON COLUMN sys_event_outbox.CHECK IS 'sys_event_outbox.CHECK 字段';

COMMENT ON TABLE sys_event_inbox IS '可靠事件 Inbox：外部/内部已消费事件去重';
COMMENT ON COLUMN sys_event_inbox.id IS '记录 UUID';
COMMENT ON COLUMN sys_event_inbox.tenant_id IS '租户 UUID';
COMMENT ON COLUMN sys_event_inbox.consumer_name IS 'sys_event_inbox.consumer_name 字段';
COMMENT ON COLUMN sys_event_inbox.event_id IS 'sys_event_inbox.event_id 字段';
COMMENT ON COLUMN sys_event_inbox.source_system IS '来源系统';
COMMENT ON COLUMN sys_event_inbox.event_type IS '事件类型';
COMMENT ON COLUMN sys_event_inbox.event_version IS '事件版本';
COMMENT ON COLUMN sys_event_inbox.payload IS '载荷 JSONB';
COMMENT ON COLUMN sys_event_inbox.event_status IS 'sys_event_inbox.event_status 字段';
COMMENT ON COLUMN sys_event_inbox.received_at IS '接收时间';
COMMENT ON COLUMN sys_event_inbox.processed_at IS '处理完成时间';
COMMENT ON COLUMN sys_event_inbox.last_error IS 'sys_event_inbox.last_error 字段';
COMMENT ON COLUMN sys_event_inbox.CHECK IS 'sys_event_inbox.CHECK 字段';

COMMENT ON TABLE sys_webhook_inbox IS 'Webhook 入站去重表：防止外部回调重复处理';
COMMENT ON COLUMN sys_webhook_inbox.id IS '记录 UUID';
COMMENT ON COLUMN sys_webhook_inbox.tenant_id IS '租户 UUID';
COMMENT ON COLUMN sys_webhook_inbox.provider IS '回调提供方';
COMMENT ON COLUMN sys_webhook_inbox.external_event_id IS '外部事件 ID';
COMMENT ON COLUMN sys_webhook_inbox.event_type IS 'sys_webhook_inbox.event_type 字段';
COMMENT ON COLUMN sys_webhook_inbox.event_version IS 'sys_webhook_inbox.event_version 字段';
COMMENT ON COLUMN sys_webhook_inbox.nonce IS 'sys_webhook_inbox.nonce 字段';
COMMENT ON COLUMN sys_webhook_inbox.payload IS '原始载荷';
COMMENT ON COLUMN sys_webhook_inbox.received_at IS '接收时间';
COMMENT ON COLUMN sys_webhook_inbox.processed_at IS '处理完成时间';
COMMENT ON COLUMN sys_webhook_inbox.last_error IS 'sys_webhook_inbox.last_error 字段';

COMMENT ON TABLE notifications IS '站内通知表：按用户投递的可读消息';
COMMENT ON COLUMN notifications.id IS '通知 UUID';
COMMENT ON COLUMN notifications.tenant_id IS '租户 UUID';
COMMENT ON COLUMN notifications.user_id IS '接收用户 UUID';
COMMENT ON COLUMN notifications.category IS '分类';
COMMENT ON COLUMN notifications.type IS 'notifications.type 字段';
COMMENT ON COLUMN notifications.title IS '标题';
COMMENT ON COLUMN notifications.body IS '正文';
COMMENT ON COLUMN notifications.status IS 'unread/read';
COMMENT ON COLUMN notifications.source_event_id IS 'notifications.source_event_id 字段';
COMMENT ON COLUMN notifications.created_at IS '创建时间';
COMMENT ON COLUMN notifications.read_at IS '已读时间';
COMMENT ON COLUMN notifications.CHECK IS 'notifications.CHECK 字段';

COMMENT ON TABLE registration_requests IS '开放注册申请表：审批通过后才创建 users 账号';
COMMENT ON COLUMN registration_requests.id IS '申请 UUID';
COMMENT ON COLUMN registration_requests.tenant_id IS '租户 UUID';
COMMENT ON COLUMN registration_requests.username IS '申请用户名';
COMMENT ON COLUMN registration_requests.email IS '邮箱';
COMMENT ON COLUMN registration_requests.password_hash IS '申请时提交的密码哈希';
COMMENT ON COLUMN registration_requests.status IS 'pending/approved/rejected';
COMMENT ON COLUMN registration_requests.submitted_at IS '提交时间';
COMMENT ON COLUMN registration_requests.submitted_ip IS 'registration_requests.submitted_ip 字段';
COMMENT ON COLUMN registration_requests.user_agent IS '申请来源 UA';
COMMENT ON COLUMN registration_requests.reviewed_by IS '审批人用户 UUID';
COMMENT ON COLUMN registration_requests.reviewed_at IS '审批时间';
COMMENT ON COLUMN registration_requests.review_note IS '审批备注';
COMMENT ON COLUMN registration_requests.created_at IS 'registration_requests.created_at 字段';
COMMENT ON COLUMN registration_requests.updated_at IS 'registration_requests.updated_at 字段';

COMMENT ON TABLE roles IS '角色元数据表：显示名/说明/排序/是否默认；授权事实源仍是 casbin_rule';
COMMENT ON COLUMN roles.id IS '角色行 UUID';
COMMENT ON COLUMN roles.tenant_id IS '租户 UUID';
COMMENT ON COLUMN roles.name IS '角色编码（如 admin）；同租户未删除范围内唯一';
COMMENT ON COLUMN roles.display_name IS '显示名（admin 对应「超级管理员」）';
COMMENT ON COLUMN roles.description IS '角色说明';
COMMENT ON COLUMN roles.is_system IS '是否系统内置（不可随意删除）';
COMMENT ON COLUMN roles.is_default IS '是否注册审批默认角色（每租户至多一个）';
COMMENT ON COLUMN roles.sort_order IS '列表排序，越小越靠前';
COMMENT ON COLUMN roles.enabled IS 'roles.enabled 字段';
COMMENT ON COLUMN roles.created_at IS '创建时间';
COMMENT ON COLUMN roles.updated_at IS '更新时间';
COMMENT ON COLUMN roles.deleted_at IS '软删除时间';

COMMENT ON TABLE permission_catalog IS '功能点清单：可配置的对象+动作元数据；enabled 只影响展示不是授权开关';
COMMENT ON COLUMN permission_catalog.id IS '自增主键';
COMMENT ON COLUMN permission_catalog.object IS '资源对象路径，如 /api/v1/users';
COMMENT ON COLUMN permission_catalog.action IS 'HTTP 动作';
COMMENT ON COLUMN permission_catalog.module IS '模块分组键';
COMMENT ON COLUMN permission_catalog.label IS '中文标签';
COMMENT ON COLUMN permission_catalog.description IS '功能说明';
COMMENT ON COLUMN permission_catalog.is_sensitive IS '是否敏感权限（矩阵高亮）';
COMMENT ON COLUMN permission_catalog.enabled IS '是否在矩阵中展示';
COMMENT ON COLUMN permission_catalog.sort_order IS '排序';
COMMENT ON COLUMN permission_catalog.created_at IS '创建时间';
COMMENT ON COLUMN permission_catalog.updated_at IS '更新时间';
COMMENT ON COLUMN permission_catalog.CHECK IS 'permission_catalog.CHECK 字段';
COMMENT ON COLUMN permission_catalog.CHECK IS 'permission_catalog.CHECK 字段';

COMMENT ON TABLE user_mfa IS '用户谷歌验证（TOTP）状态：密钥密文 + 恢复码哈希';
COMMENT ON COLUMN user_mfa.user_id IS '用户 UUID（主键之一）';
COMMENT ON COLUMN user_mfa.tenant_id IS '租户 UUID';
COMMENT ON COLUMN user_mfa.totp_secret_enc IS '已绑定密钥的 AES-256-GCM 密文';
COMMENT ON COLUMN user_mfa.pending_secret_enc IS '待确认绑定的密钥密文';
COMMENT ON COLUMN user_mfa.pending_created_at IS '待绑定密钥生成时间';
COMMENT ON COLUMN user_mfa.enabled IS '是否启用二步验证';
COMMENT ON COLUMN user_mfa.confirmed_at IS '首次确认绑定时间';
COMMENT ON COLUMN user_mfa.last_verified_at IS '最近验证成功时间';
COMMENT ON COLUMN user_mfa.last_login_step IS '最近登录成功的 TOTP 时间步';
COMMENT ON COLUMN user_mfa.last_challenge_jti IS '最近消费的登录挑战 jti（诊断冗余）';
COMMENT ON COLUMN user_mfa.failed_attempts IS '连续验证失败次数';
COMMENT ON COLUMN user_mfa.locked_until IS '验证锁定截止时间';
COMMENT ON COLUMN user_mfa.recovery_codes IS '恢复码 SHA-256 摘要数组（不可回看明文）';
COMMENT ON COLUMN user_mfa.created_at IS '创建时间';
COMMENT ON COLUMN user_mfa.updated_at IS '更新时间';
COMMENT ON COLUMN user_mfa.CHECK IS 'user_mfa.CHECK 字段';
COMMENT ON COLUMN user_mfa.CHECK IS 'user_mfa.CHECK 字段';

COMMENT ON TABLE user_mfa_challenge_jtis IS 'MFA 登录挑战 jti 已用表：防止短期票据重放换取访问令牌';
COMMENT ON COLUMN user_mfa_challenge_jtis.user_id IS '用户 UUID';
COMMENT ON COLUMN user_mfa_challenge_jtis.tenant_id IS '租户 UUID';
COMMENT ON COLUMN user_mfa_challenge_jtis.jti IS '挑战票据唯一 ID';
COMMENT ON COLUMN user_mfa_challenge_jtis.used_at IS '消费时间';
COMMENT ON COLUMN user_mfa_challenge_jtis.CHECK IS 'user_mfa_challenge_jtis.CHECK 字段';

COMMENT ON TABLE external_identity_providers IS '第三方登录平台目录：端点为示例域，真实密钥不入库';
COMMENT ON COLUMN external_identity_providers.id IS 'external_identity_providers.id 字段';
COMMENT ON COLUMN external_identity_providers.name IS '平台编码主键，如 google';
COMMENT ON COLUMN external_identity_providers.display_name IS '显示名';
COMMENT ON COLUMN external_identity_providers.protocol IS 'oidc/oauth2 等';
COMMENT ON COLUMN external_identity_providers.authorization_endpoint IS '授权端点 URL';
COMMENT ON COLUMN external_identity_providers.token_endpoint IS '令牌端点 URL';
COMMENT ON COLUMN external_identity_providers.userinfo_endpoint IS '用户信息端点 URL';
COMMENT ON COLUMN external_identity_providers.issuer IS 'OIDC issuer';
COMMENT ON COLUMN external_identity_providers.enabled IS '是否启用';
COMMENT ON COLUMN external_identity_providers.is_system IS '是否系统预置';
COMMENT ON COLUMN external_identity_providers.config IS 'external_identity_providers.config 字段';
COMMENT ON COLUMN external_identity_providers.sort_order IS '排序';
COMMENT ON COLUMN external_identity_providers.created_at IS '创建时间';
COMMENT ON COLUMN external_identity_providers.updated_at IS '更新时间';
COMMENT ON COLUMN external_identity_providers.CHECK IS 'external_identity_providers.CHECK 字段';

COMMENT ON TABLE user_external_identities IS '用户与第三方账号绑定及公开资料快照';
COMMENT ON COLUMN user_external_identities.id IS '绑定记录 UUID';
COMMENT ON COLUMN user_external_identities.tenant_id IS '租户 UUID';
COMMENT ON COLUMN user_external_identities.user_id IS '本系统用户 UUID';
COMMENT ON COLUMN user_external_identities.provider IS '平台编码，对应 external_identity_providers.name';
COMMENT ON COLUMN user_external_identities.provider_user_id IS '第三方用户唯一 ID';
COMMENT ON COLUMN user_external_identities.provider_username IS '第三方用户名';
COMMENT ON COLUMN user_external_identities.email IS '第三方邮箱快照';
COMMENT ON COLUMN user_external_identities.display_name IS '第三方显示名快照';
COMMENT ON COLUMN user_external_identities.avatar_url IS '头像 URL';
COMMENT ON COLUMN user_external_identities.profile IS '公开资料 JSON';
COMMENT ON COLUMN user_external_identities.scopes IS '授权 scopes';
COMMENT ON COLUMN user_external_identities.credential_ref IS '令牌在 KMS/密钥库中的引用，不存明文令牌';
COMMENT ON COLUMN user_external_identities.token_expires_at IS '令牌过期时间';
COMMENT ON COLUMN user_external_identities.linked_at IS '绑定时间';
COMMENT ON COLUMN user_external_identities.last_login_at IS '最近用该身份登录时间';
COMMENT ON COLUMN user_external_identities.status IS '绑定状态';
COMMENT ON COLUMN user_external_identities.created_at IS '创建时间';
COMMENT ON COLUMN user_external_identities.updated_at IS '更新时间';
COMMENT ON COLUMN user_external_identities.deleted_at IS '解绑/软删除时间';
COMMENT ON COLUMN user_external_identities.CHECK IS 'user_external_identities.CHECK 字段';
COMMENT ON COLUMN user_external_identities.CHECK IS 'user_external_identities.CHECK 字段';
COMMENT ON COLUMN user_external_identities.CHECK IS 'user_external_identities.CHECK 字段';
COMMENT ON COLUMN user_external_identities.CHECK IS 'user_external_identities.CHECK 字段';

COMMENT ON TABLE platform_modules IS '平台模块目录：编码、版本与 Features 映射；不等于租户授权';
COMMENT ON COLUMN platform_modules.code IS '模块编码主键';
COMMENT ON COLUMN platform_modules.name IS '模块中文名';
COMMENT ON COLUMN platform_modules.description IS '模块说明';
COMMENT ON COLUMN platform_modules.latest_version IS '目录中登记的最新版本号';
COMMENT ON COLUMN platform_modules.feature_key IS '对应配置 Features 开关键（可空表示核心）';
COMMENT ON COLUMN platform_modules.is_core IS '是否核心模块（不可关闭）';
COMMENT ON COLUMN platform_modules.created_at IS '创建时间';
COMMENT ON COLUMN platform_modules.updated_at IS '更新时间';

COMMENT ON TABLE platform_module_dependencies IS '模块依赖边：启用集合必须闭合且无环';
COMMENT ON COLUMN platform_module_dependencies.module_code IS '模块编码';
COMMENT ON COLUMN platform_module_dependencies.depends_on_code IS '所依赖的模块编码';
COMMENT ON COLUMN platform_module_dependencies.created_at IS '创建时间';

COMMENT ON TABLE platform_releases IS '生产版本清单头：发布后不可覆盖，升级需新建版本';
COMMENT ON COLUMN platform_releases.code IS '发布版本编码主键';
COMMENT ON COLUMN platform_releases.name IS '发布名称';
COMMENT ON COLUMN platform_releases.core_version IS 'platform_releases.core_version 字段';
COMMENT ON COLUMN platform_releases.status IS '状态（草稿/已发布等）';
COMMENT ON COLUMN platform_releases.created_at IS '创建时间';
COMMENT ON COLUMN platform_releases.published_at IS '发布时间';
COMMENT ON COLUMN platform_releases.created_by IS '创建人';

COMMENT ON TABLE telegram_settings IS 'Telegram 通知配置：总开关默认开启，修改后按 revision 热更新';
COMMENT ON COLUMN telegram_settings.id IS '配置 UUID';
COMMENT ON COLUMN telegram_settings.tenant_id IS '租户 UUID';
COMMENT ON COLUMN telegram_settings.enabled IS 'Telegram 通知总开关，默认开启';
COMMENT ON COLUMN telegram_settings.bot_token_enc IS '机器人令牌密文，接口不回传明文';
COMMENT ON COLUMN telegram_settings.chat_id IS '接收通知的会话或频道 ID';
COMMENT ON COLUMN telegram_settings.api_base IS 'Telegram Bot API 根地址';
COMMENT ON COLUMN telegram_settings.parse_mode IS '消息解析格式';
COMMENT ON COLUMN telegram_settings.message_thread_id IS '论坛话题编号，可空';
COMMENT ON COLUMN telegram_settings.notify_login IS '是否通知登录操作';
COMMENT ON COLUMN telegram_settings.notify_user IS '是否通知用户操作';
COMMENT ON COLUMN telegram_settings.notify_authz IS '是否通知授权操作';
COMMENT ON COLUMN telegram_settings.notify_lifecycle IS '是否通知账户状态操作';
COMMENT ON COLUMN telegram_settings.notify_task IS '是否通知任务操作';
COMMENT ON COLUMN telegram_settings.notify_file IS '是否通知文件操作';
COMMENT ON COLUMN telegram_settings.notify_security IS '是否通知安全相关操作';
COMMENT ON COLUMN telegram_settings.notify_other IS '是否通知其他操作';
COMMENT ON COLUMN telegram_settings.include_success IS '是否通知成功操作';
COMMENT ON COLUMN telegram_settings.include_failure IS '是否通知失败操作';
COMMENT ON COLUMN telegram_settings.revision IS '配置版本号，供热更新比对';
COMMENT ON COLUMN telegram_settings.updated_by IS '最近修改人';
COMMENT ON COLUMN telegram_settings.created_at IS '创建时间';
COMMENT ON COLUMN telegram_settings.updated_at IS '更新时间';

COMMENT ON TABLE telegram_notify_rules IS 'Telegram 按操作动作控制是否发送通知';
COMMENT ON COLUMN telegram_notify_rules.id IS '规则 UUID';
COMMENT ON COLUMN telegram_notify_rules.tenant_id IS '租户 UUID';
COMMENT ON COLUMN telegram_notify_rules.event_key IS '审计动作编码';
COMMENT ON COLUMN telegram_notify_rules.label IS '操作显示名';
COMMENT ON COLUMN telegram_notify_rules.enabled IS '该操作是否发送通知';
COMMENT ON COLUMN telegram_notify_rules.created_at IS '创建时间';
COMMENT ON COLUMN telegram_notify_rules.updated_at IS '更新时间';

COMMENT ON TABLE telegram_delivery_logs IS 'Telegram 通知投递记录';
COMMENT ON COLUMN telegram_delivery_logs.id IS '投递记录 UUID';
COMMENT ON COLUMN telegram_delivery_logs.tenant_id IS '租户 UUID';
COMMENT ON COLUMN telegram_delivery_logs.event_key IS '触发通知的动作';
COMMENT ON COLUMN telegram_delivery_logs.status IS '投递状态';
COMMENT ON COLUMN telegram_delivery_logs.detail IS '投递结果说明';
COMMENT ON COLUMN telegram_delivery_logs.created_at IS '创建时间';

COMMENT ON TABLE platform_release_items IS '生产版本钉选的模块精确版本';
COMMENT ON COLUMN platform_release_items.release_code IS '所属发布编码';
COMMENT ON COLUMN platform_release_items.module_code IS '模块编码';
COMMENT ON COLUMN platform_release_items.module_version IS '钉选的模块版本号';

COMMIT;
