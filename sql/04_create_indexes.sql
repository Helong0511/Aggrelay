-- ============================================================================
-- Aggrelay 标准平台全量基线 · 04 创建索引
-- 目标 PostgreSQL 16 / UTF-8 / UTC。
--
-- 【事实源】下列 47 条语句逐字取自 deploy/migrations/0001~0019，按迁移顺序排列去重。
-- 【类型】唯一索引 / 部分唯一索引 / 部分索引 / 表达式索引 / 复合键集分页索引 / GIN 索引。
-- 【设计口径】
--   · 租户隔离：几乎所有索引以 tenant_id 打头，避免跨租户全表扫描；
--   · 键集分页：(tenant_id, created_at DESC, id DESC) 支撑严格 < 游标；
--   · 部分索引：软删除、待清理、终态事件等场景只索引有效行，避免索引膨胀；
--   · 幽灵防护：唯一部分索引保证同租户用户名、幂等键、外部账号、外部事件不重复。
-- 【幂等】全部 CREATE INDEX IF NOT EXISTS / CREATE UNIQUE INDEX IF NOT EXISTS。
-- ============================================================================

BEGIN;

-- 来源：0001_users.sql
CREATE UNIQUE INDEX IF NOT EXISTS users_tenant_username_uniq
    ON users (tenant_id, username)
    WHERE deleted_at IS NULL;

-- 来源：0001_users.sql
CREATE INDEX IF NOT EXISTS users_tenant_status_idx
    ON users (tenant_id, status)
    WHERE deleted_at IS NULL;

-- 来源：0002_audit_logs.sql
CREATE INDEX IF NOT EXISTS audit_logs_tenant_time_idx
    ON audit_logs (tenant_id, created_at DESC);

-- 来源：0003_casbin_rule.sql
CREATE UNIQUE INDEX IF NOT EXISTS casbin_rule_unique_idx
    ON casbin_rule (ptype, v0, v1, v2, v3, v4, v5);

-- 来源：0004_idempotency_keys.sql
CREATE UNIQUE INDEX IF NOT EXISTS idempotency_keys_unique_idx
    ON idempotency_keys (tenant_id, scope, idempotency_key);

-- 来源：0004_idempotency_keys.sql
CREATE INDEX IF NOT EXISTS idempotency_keys_expires_idx
    ON idempotency_keys (expires_at);

-- 来源：0005_security_events.sql
CREATE INDEX IF NOT EXISTS security_events_created_idx
    ON security_events (created_at);

-- 来源：0005_security_events.sql
CREATE INDEX IF NOT EXISTS security_events_type_time_idx
    ON security_events (event_type, created_at DESC);

-- 来源：0006_files.sql
CREATE INDEX IF NOT EXISTS files_tenant_created_idx
    ON files (tenant_id, created_at DESC);

-- 来源：0008_files_deleted_at.sql
CREATE INDEX IF NOT EXISTS files_deleted_at_idx
    ON files (deleted_at)
    WHERE status = 'deleted';

-- 来源：0009_upload_sessions.sql
CREATE INDEX IF NOT EXISTS upload_sessions_owner_idx
    ON upload_sessions (tenant_id, uploader_user_id, id);

-- 来源：0009_upload_sessions.sql
CREATE INDEX IF NOT EXISTS upload_sessions_expires_idx
    ON upload_sessions (tenant_id, expires_at)
    WHERE status IN ('uploading', 'merging');

-- 来源：0010_tasks.sql
CREATE INDEX IF NOT EXISTS tasks_tenant_created_idx
    ON tasks (tenant_id, created_at DESC, id DESC);

-- 来源：0010_tasks.sql
CREATE INDEX IF NOT EXISTS tasks_tenant_status_created_idx
    ON tasks (tenant_id, status, created_at DESC, id DESC);

-- 来源：0010_tasks.sql
CREATE INDEX IF NOT EXISTS task_receipts_tenant_task_created_idx
    ON task_receipts (tenant_id, task_id, created_at DESC, id DESC);

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_event_outbox_claim_idx
    ON sys_event_outbox (event_status, available_at, created_at)
    WHERE event_status IN ('pending', 'failed');

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_event_outbox_tenant_created_idx
    ON sys_event_outbox (tenant_id, created_at DESC, id DESC);

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_event_outbox_tenant_status_created_idx
    ON sys_event_outbox (tenant_id, event_status, created_at DESC, id DESC);

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_event_outbox_status_created_idx
    ON sys_event_outbox (event_status, created_at);

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_event_inbox_tenant_received_idx
    ON sys_event_inbox (tenant_id, received_at DESC, id DESC);

-- 来源：0011_event_outbox_webhook_inbox.sql
CREATE INDEX IF NOT EXISTS sys_webhook_inbox_tenant_received_idx
    ON sys_webhook_inbox (tenant_id, received_at DESC, id DESC);

-- 来源：0012_notifications.sql
CREATE INDEX IF NOT EXISTS notifications_tenant_user_created_idx
    ON notifications (tenant_id, user_id, created_at DESC, id DESC);

-- 来源：0012_notifications.sql
CREATE INDEX IF NOT EXISTS notifications_tenant_user_status_created_idx
    ON notifications (tenant_id, user_id, status, created_at DESC, id DESC);

-- 来源：0012_notifications.sql
CREATE INDEX IF NOT EXISTS notifications_created_idx ON notifications (created_at);

-- 来源：0013_registration.sql
CREATE UNIQUE INDEX IF NOT EXISTS tenants_slug_uniq ON tenants (lower(slug));

-- 来源：0013_registration.sql
CREATE UNIQUE INDEX IF NOT EXISTS registration_pending_uniq
    ON registration_requests (tenant_id, username)
    WHERE status = 'pending';

-- 来源：0013_registration.sql
CREATE INDEX IF NOT EXISTS registration_tenant_status_time_idx
    ON registration_requests (tenant_id, status, submitted_at DESC, id DESC);

-- 来源：0016_admin_configurable.sql
CREATE UNIQUE INDEX IF NOT EXISTS roles_tenant_name_uniq
    ON roles (tenant_id, name)
    WHERE deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql
CREATE UNIQUE INDEX IF NOT EXISTS roles_tenant_default_uniq
    ON roles (tenant_id)
    WHERE is_default AND deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS roles_tenant_order_idx
    ON roles (tenant_id, sort_order, name)
    WHERE deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS permission_catalog_module_order_idx
    ON permission_catalog (module, sort_order, object, action);

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS users_tenant_status_created_idx
    ON users (tenant_id, status, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS users_tenant_email_idx
    ON users (tenant_id, lower(email))
    WHERE deleted_at IS NULL AND email <> '';

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS audit_logs_tenant_target_time_idx
    ON audit_logs (tenant_id, target_type, target_id, created_at DESC)
    WHERE target_id <> '';

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS audit_logs_tenant_action_time_idx
    ON audit_logs (tenant_id, action, created_at DESC);

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS audit_logs_tenant_actor_time_idx
    ON audit_logs (tenant_id, actor_username, created_at DESC)
    WHERE actor_username <> '';

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS casbin_rule_p_tenant_subject_idx
    ON casbin_rule (v1, ptype, v0)
    WHERE ptype = 'p';

-- 来源：0016_admin_configurable.sql
CREATE INDEX IF NOT EXISTS casbin_rule_g_tenant_user_idx
    ON casbin_rule (v2, ptype, v0)
    WHERE ptype = 'g';

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS users_tenant_subject_created_idx
    ON users (tenant_id, subject_type, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS users_tenant_parent_idx
    ON users (tenant_id, parent_user_id)
    WHERE deleted_at IS NULL AND parent_user_id IS NOT NULL;

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS users_tenant_external_ref_idx
    ON users (tenant_id, external_ref)
    WHERE deleted_at IS NULL AND external_ref <> '';

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS users_profile_gin_idx
    ON users USING GIN (profile);

-- 来源：0018_user_extensions.sql
CREATE UNIQUE INDEX IF NOT EXISTS user_mfa_tenant_user_uniq
    ON user_mfa (tenant_id, user_id);

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS user_mfa_tenant_enabled_idx
    ON user_mfa (tenant_id, enabled)
    WHERE enabled;

-- 来源：0020_mfa_challenge_jtis.sql
CREATE INDEX IF NOT EXISTS user_mfa_challenge_jtis_tenant_used_idx
    ON user_mfa_challenge_jtis (tenant_id, used_at);

-- 来源：0018_user_extensions.sql
CREATE UNIQUE INDEX IF NOT EXISTS user_external_tenant_provider_uid_uniq
    ON user_external_identities (tenant_id, provider, provider_user_id)
    WHERE deleted_at IS NULL;

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS user_external_tenant_user_idx
    ON user_external_identities (tenant_id, user_id, linked_at DESC)
    WHERE deleted_at IS NULL;

-- 来源：0018_user_extensions.sql
CREATE INDEX IF NOT EXISTS user_external_tenant_provider_time_idx
    ON user_external_identities (tenant_id, provider, linked_at DESC)
    WHERE deleted_at IS NULL;
COMMIT;
