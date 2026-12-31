-- ============================================================================
-- Aggrelay 标准平台全量基线 · 安装后结构验收
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【用法】psql -h <host> -U <db_user> -d <db_name> -f sql/verify.sql
--  配合 \set ON_ERROR_STOP on，任一断言失败即以非零退出码结束，可直接用于 CI / 上线门禁。
-- 【事实源】下列对象清单由 deploy/migrations/0001~0026 自动提取生成：
--   35 张表 / 59 个索引 / 6 个视图 / 12 个触发器 / 追加具名约束随迁移同步。
-- 【角色】每租户 7 个内置角色：超级管理员(admin)、管理员、财务、营运、操作员、代理、客户。
-- 【边界】本文件校验「结构 + 初始化数据 + 脱敏」，不校验业务功能；
--  功能验证由 go test ./...、真实登录 API 综合测试与浏览器回归提供证据。
-- ============================================================================

\set ON_ERROR_STOP on
\echo '=== Aggrelay 全量基线结构验收开始 ==='

-- ----------------------------------------------------------------------------
-- 1. 对象存在性断言
-- ----------------------------------------------------------------------------
DO $$
DECLARE
    v_tables TEXT[] := ARRAY[
    'api_endpoint_keys', 'api_endpoint_request_logs', 'api_endpoints',
    'audit_logs', 'casbin_policy_version', 'casbin_rule', 'external_identity_providers', 'files',
    'idempotency_keys', 'login_ip_locks', 'notifications', 'permission_catalog', 'platform_module_dependencies',
    'platform_modules', 'platform_release_items', 'platform_releases', 'registration_requests',
    'resource_schedule_logs', 'roles', 'scheduler_job_runs', 'scheduler_jobs', 'schema_migrations', 'security_events',
    'sys_event_inbox', 'sys_event_outbox', 'sys_webhook_inbox', 'system_settings',
    'task_receipts', 'tasks', 'telegram_delivery_logs', 'telegram_notify_rules', 'telegram_settings',
    'tenants', 'upload_parts', 'upload_sessions',
    'user_external_identities', 'user_mfa', 'user_mfa_challenge_jtis', 'user_sessions', 'user_status_logs', 'users'
    ];
    v_indexes TEXT[] := ARRAY[
    'api_endpoint_keys_owner_idx',
    'api_endpoint_request_logs_endpoint_time_idx', 'api_endpoints_tenant_enabled_idx',
    'audit_logs_tenant_action_time_idx', 'audit_logs_tenant_actor_time_idx', 'audit_logs_tenant_target_time_idx', 'audit_logs_tenant_time_idx',
    'casbin_rule_g_tenant_user_idx', 'casbin_rule_p_tenant_subject_idx', 'casbin_rule_unique_idx', 'files_deleted_at_idx',
    'files_tenant_created_idx', 'idempotency_keys_expires_idx', 'idempotency_keys_unique_idx', 'login_ip_locks_tenant_until_idx', 'notifications_created_idx',
    'notifications_tenant_user_created_idx', 'notifications_tenant_user_status_created_idx', 'permission_catalog_code_uniq', 'permission_catalog_module_order_idx', 'registration_pending_uniq',
    'resource_schedule_logs_created_idx',
    'registration_tenant_status_time_idx', 'roles_tenant_default_uniq', 'roles_tenant_name_uniq', 'roles_tenant_order_idx',
    'scheduler_job_runs_job_started_idx', 'scheduler_jobs_enabled_idx',
    'security_events_created_idx', 'security_events_type_time_idx', 'sys_event_inbox_tenant_received_idx', 'sys_event_outbox_claim_idx',
    'sys_event_outbox_status_created_idx', 'sys_event_outbox_tenant_created_idx', 'sys_event_outbox_tenant_status_created_idx', 'sys_webhook_inbox_tenant_received_idx',
    'system_settings_tenant_idx',
    'telegram_delivery_logs_tenant_created_idx', 'telegram_notify_rules_tenant_idx',
    'task_receipts_tenant_task_created_idx', 'tasks_tenant_created_idx', 'tasks_tenant_status_created_idx', 'tenants_slug_uniq',
    'platform_modules_feature_key_idx', 'platform_release_items_module_idx',
    'upload_sessions_expires_idx', 'upload_sessions_owner_idx', 'user_external_tenant_provider_time_idx', 'user_external_tenant_provider_uid_uniq',
    'user_external_tenant_user_idx', 'user_mfa_challenge_jtis_tenant_used_idx', 'user_mfa_tenant_enabled_idx', 'user_mfa_tenant_user_uniq',
    'user_sessions_tenant_expires_idx', 'user_sessions_tenant_user_active_idx',
    'user_status_logs_tenant_time_idx', 'user_status_logs_tenant_user_time_idx', 'users_frozen_until_idx', 'users_profile_gin_idx',
    'users_tenant_email_idx', 'users_tenant_external_ref_idx', 'users_tenant_parent_idx', 'users_tenant_status_created_idx',
    'users_tenant_status_idx', 'users_tenant_subject_created_idx', 'users_tenant_username_uniq'
    ];
    v_views TEXT[] := ARRAY[
    'v_permission_catalog', 'v_roles_catalog', 'v_user_extensions', 'v_user_external_identities',
    'v_user_mfa_status', 'v_user_settings'
    ];
    v_triggers TEXT[] := ARRAY[
    'trg_users_updated_at', 'trg_tenants_updated_at', 'trg_registration_requests_updated_at', 'trg_tasks_updated_at',
    'trg_upload_sessions_updated_at', 'trg_roles_updated_at', 'trg_permission_catalog_updated_at', 'trg_casbin_rule_updated_at',
    'trg_user_mfa_updated_at', 'trg_external_identity_providers_updated_at', 'trg_user_external_identities_updated_at',
    'trg_platform_modules_updated_at'
    ];
    v_constraints TEXT[] := ARRAY[
    'audit_logs_actor_check', 'audit_logs_after_check', 'audit_logs_before_check', 'audit_logs_target_check',
    'casbin_rule_domain_check', 'casbin_rule_ptype_check', 'casbin_rule_subject_check', 'files_status_check',
    'user_external_provider_fk', 'user_external_user_fk', 'user_mfa_challenge_jtis_user_fk', 'user_mfa_user_fk', 'users_display_name_check',
    'users_email_check', 'users_external_ref_check', 'users_failed_login_check', 'users_locale_check',
    'users_notes_check', 'users_parent_user_fk', 'users_phone_check', 'users_profile_check',
    'users_status_check', 'users_status_reason_check', 'users_status_remark_check',
    'users_subject_type_check', 'users_timezone_check', 'users_username_check'
    ];
    v_missing TEXT[];
BEGIN
    SELECT array_agg(x) INTO v_missing FROM unnest(v_tables) x
      WHERE to_regclass('public.' || x) IS NULL;
    IF v_missing IS NOT NULL THEN RAISE EXCEPTION '缺失表: %', v_missing; END IF;

    SELECT array_agg(x) INTO v_missing FROM unnest(v_indexes) x
      WHERE NOT EXISTS (SELECT 1 FROM pg_indexes i WHERE i.schemaname = 'public' AND i.indexname = x);
    IF v_missing IS NOT NULL THEN RAISE EXCEPTION '缺失索引: %', v_missing; END IF;

    SELECT array_agg(x) INTO v_missing FROM unnest(v_views) x
      WHERE to_regclass('public.' || x) IS NULL
         OR (SELECT c.relkind FROM pg_class c WHERE c.oid = to_regclass('public.' || x)) <> 'v';
    IF v_missing IS NOT NULL THEN RAISE EXCEPTION '缺失视图: %', v_missing; END IF;

    SELECT array_agg(x) INTO v_missing FROM unnest(v_triggers) x
      WHERE NOT EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgname = x AND NOT t.tgisinternal);
    IF v_missing IS NOT NULL THEN RAISE EXCEPTION '缺失 updated_at 事件: %', v_missing; END IF;

    SELECT array_agg(x) INTO v_missing FROM unnest(v_constraints) x
      WHERE NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conname = x);
    IF v_missing IS NOT NULL THEN RAISE EXCEPTION '缺失追加约束: %', v_missing; END IF;

    IF to_regprocedure('public.aggrelay_set_updated_at()') IS NULL THEN
        RAISE EXCEPTION '缺失触发器函数 aggrelay_set_updated_at()';
    END IF;
END;
$$;

-- ----------------------------------------------------------------------------
-- 2. 初始化数据与台账断言
-- ----------------------------------------------------------------------------
DO $$
DECLARE
    v_tenants INT; v_roles INT; v_catalog INT; v_providers INT;
    v_ledger INT; v_users INT; v_policies INT;
BEGIN
    SELECT count(*) INTO v_tenants FROM tenants;
    SELECT count(*) INTO v_roles FROM roles;
    SELECT count(*) INTO v_catalog FROM permission_catalog;
    SELECT count(*) INTO v_providers FROM external_identity_providers;
    SELECT count(*) INTO v_ledger FROM schema_migrations;
    SELECT count(*) INTO v_users FROM users;
    SELECT count(*) INTO v_policies FROM casbin_rule WHERE ptype = 'p';

    IF v_tenants < 1 THEN RAISE EXCEPTION '首个租户未初始化'; END IF;
    IF v_roles < 7 * v_tenants THEN
        RAISE EXCEPTION '角色元数据不足：期望每租户 7 个，实际 % 个 / % 租户', v_roles, v_tenants;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM roles WHERE name = 'admin' AND display_name = '超级管理员' AND deleted_at IS NULL
    ) THEN
        RAISE EXCEPTION 'admin 角色显示名必须为「超级管理员」';
    END IF;
    IF (SELECT count(*) FROM roles WHERE name IN ('admin','manager','finance','operations','operator','agent','customer') AND deleted_at IS NULL)
       < 7 * v_tenants THEN
        RAISE EXCEPTION '七角色未齐备（超级管理员/管理员/财务/营运/操作员/代理/客户）';
    END IF;
    IF v_catalog <> 70 THEN
        RAISE EXCEPTION '功能点清单应为 70 条，实际 % 条', v_catalog;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM permission_catalog WHERE object = '/api/v1/user-security' AND action = 'GET'
    ) THEN
        RAISE EXCEPTION '缺少超级管理员安全凭据查看功能点 /api/v1/user-security GET';
    END IF;
    IF v_providers <> 6 THEN
        RAISE EXCEPTION '第三方平台目录应为 6 条，实际 % 条', v_providers;
    END IF;
    IF v_ledger <> 35 THEN
        RAISE EXCEPTION '迁移版本台账应为 35 条，实际 % 条', v_ledger;
    END IF;
    IF v_users <> 0 THEN
        RAISE EXCEPTION '基线不得内置任何用户账号，实际 % 个；请用 aggrelay-bootstrap 创建', v_users;
    END IF;
    IF v_policies < 80 * v_tenants THEN
        RAISE EXCEPTION 'admin/角色策略基线不足：期望每租户至少 80 条 p 规则，实际 % 条', v_policies;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM casbin_rule
        WHERE ptype = 'p' AND v0 = 'admin' AND v2 = '/api/v1/user-security' AND v3 = 'GET'
    ) THEN
        RAISE EXCEPTION '超级管理员缺少 user-security GET 策略';
    END IF;
END;
$$;

-- 安全纪元必须存在、非空且从 1 起；旧 JWT 缺少 sev 时为 0，会在认证中间件被拒绝。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'public' AND table_name = 'users'
          AND column_name = 'security_epoch' AND data_type = 'bigint'
          AND is_nullable = 'NO' AND column_default LIKE '1%'
    ) THEN
        RAISE EXCEPTION 'users.security_epoch 定义不符合要求';
    END IF;
    IF EXISTS (SELECT 1 FROM users WHERE security_epoch < 1) THEN
        RAISE EXCEPTION 'users.security_epoch 存在小于 1 的值';
    END IF;
END;
$$;

-- 迁移台账 checksum 必须与 deploy/migrations/*.sql 一致（G17 门禁静态比对，
-- 这里再做一次「非空且长度固定 64」的运行时校验）。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM schema_migrations WHERE char_length(checksum) <> 64 OR checksum !~ '^[0-9a-f]{64}$') THEN
        RAISE EXCEPTION '迁移台账存在非法 SHA-256 校验和';
    END IF;
END;
$$;

-- ----------------------------------------------------------------------------
-- 3. 脱敏与约束生效断言
-- ----------------------------------------------------------------------------
DO $$
DECLARE
    v_bad TEXT[];
BEGIN
    -- 视图输出列不得出现密码哈希、密钥密文、恢复码、票据标识或令牌引用明文。
    SELECT array_agg(DISTINCT c.table_name || '.' || c.column_name) INTO v_bad
    FROM information_schema.columns c
    WHERE c.table_schema = 'public'
      AND c.table_name IN (SELECT unnest(ARRAY['v_permission_catalog', 'v_roles_catalog', 'v_user_extensions', 'v_user_external_identities', 'v_user_mfa_status', 'v_user_settings']))
      AND c.column_name IN ('password_hash', 'totp_secret_enc', 'pending_secret_enc',
                            'recovery_codes', 'last_challenge_jti', 'credential_ref',
                            'access_token', 'refresh_token', 'client_secret');
    IF v_bad IS NOT NULL THEN RAISE EXCEPTION '只读视图暴露敏感列: %', v_bad; END IF;

    -- 本基线面向全新空库，所有 CHECK / FK 必须完全生效。
    IF EXISTS (SELECT 1 FROM pg_constraint c
               JOIN pg_class r ON r.oid = c.conrelid
               JOIN pg_namespace n ON n.oid = r.relnamespace
               WHERE n.nspname = 'public' AND c.convalidated = false) THEN
        RAISE EXCEPTION '存在 NOT VALID 约束，基线安装不应出现未校验约束';
    END IF;
END;
$$;

-- ----------------------------------------------------------------------------
-- 4. 结构清单输出（供上线留证）
-- ----------------------------------------------------------------------------
\echo '--- 对象数量 ---'
SELECT
    (SELECT count(*) FROM information_schema.tables
      WHERE table_schema = 'public' AND table_type = 'BASE TABLE') AS tables,
    (SELECT count(*) FROM pg_indexes WHERE schemaname = 'public') AS indexes,
    (SELECT count(*) FROM pg_views WHERE schemaname = 'public') AS views,
    (SELECT count(*) FROM pg_trigger t JOIN pg_class r ON r.oid = t.tgrelid
      JOIN pg_namespace n ON n.oid = r.relnamespace
      WHERE n.nspname = 'public' AND NOT t.tgisinternal) AS triggers,
    (SELECT count(*) FROM pg_constraint c JOIN pg_class r ON r.oid = c.conrelid
      JOIN pg_namespace n ON n.oid = r.relnamespace WHERE n.nspname = 'public') AS constraints,
    (SELECT count(*) FROM tenants) AS tenants,
    (SELECT count(*) FROM roles) AS roles,
    (SELECT count(*) FROM permission_catalog) AS permission_catalog,
    (SELECT count(*) FROM casbin_rule WHERE ptype = 'p') AS p_policies,
    (SELECT count(*) FROM schema_migrations) AS migration_versions;

\echo '--- 触发器清单 ---'
SELECT r.relname AS table_name, t.tgname AS trigger_name
FROM pg_trigger t JOIN pg_class r ON r.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = r.relnamespace
WHERE n.nspname = 'public' AND NOT t.tgisinternal
ORDER BY r.relname;

\echo '--- 迁移版本台账 ---'
SELECT version, left(checksum, 12) AS checksum_prefix, applied_at FROM schema_migrations ORDER BY version;

\echo '=== VERIFY_OK：全部结构、数据、脱敏与约束断言通过 ==='
