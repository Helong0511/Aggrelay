-- ============================================================================
-- Aggrelay 标准平台全量基线 · 04 创建索引
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【事实源】下列索引语句逐字取自 deploy/migrations/0001~0022，按迁移顺序排列去重。
--   0021 的单行版本表仅使用主键，不新增独立索引。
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

-- 来源：0023_platform_module_catalog.sql
CREATE INDEX IF NOT EXISTS platform_modules_feature_key_idx
    ON platform_modules (feature_key);

-- 来源：0023_platform_module_catalog.sql
CREATE INDEX IF NOT EXISTS platform_release_items_module_idx
    ON platform_release_items (module_code, release_code);

-- 来源：0026_v2_core_settings_scheduler_api.sql
CREATE INDEX IF NOT EXISTS system_settings_tenant_idx
    ON system_settings (tenant_id, setting_key);
CREATE INDEX IF NOT EXISTS scheduler_jobs_enabled_idx
    ON scheduler_jobs (enabled, job_key);
CREATE INDEX IF NOT EXISTS scheduler_job_runs_job_started_idx
    ON scheduler_job_runs (job_id, started_at DESC);
CREATE INDEX IF NOT EXISTS api_endpoints_tenant_enabled_idx
    ON api_endpoints (tenant_id, enabled, endpoint_key);
CREATE INDEX IF NOT EXISTS api_endpoint_keys_owner_idx
    ON api_endpoint_keys (tenant_id, owner_user_id)
    WHERE owner_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS api_endpoint_request_logs_endpoint_time_idx
    ON api_endpoint_request_logs (endpoint_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS permission_catalog_code_uniq
    ON permission_catalog (code) WHERE code <> '';

-- 来源：0027_user_lifecycle.sql
CREATE INDEX IF NOT EXISTS user_status_logs_tenant_user_time_idx
    ON user_status_logs (tenant_id, user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS user_status_logs_tenant_time_idx
    ON user_status_logs (tenant_id, created_at DESC);

-- 来源：0028_userlife_unfreeze_job.sql
CREATE INDEX IF NOT EXISTS users_frozen_until_idx
    ON users (status_until ASC, id ASC)
    WHERE status = 'frozen' AND status_until IS NOT NULL AND deleted_at IS NULL;

-- ----------------------------------------------------------------------------
-- 索引中文注释：说明用途，便于 DBA 评估与审计
-- ----------------------------------------------------------------------------
COMMENT ON INDEX users_tenant_username_uniq IS '同租户未删除用户名唯一，防止重复注册';
COMMENT ON INDEX users_tenant_status_idx IS '按租户+状态过滤有效用户';
COMMENT ON INDEX audit_logs_tenant_time_idx IS '租户内按时间倒序查审计';
COMMENT ON INDEX casbin_rule_unique_idx IS 'Casbin 规则全列唯一，防重复策略';
COMMENT ON INDEX idempotency_keys_unique_idx IS '租户+作用域+幂等键唯一';
COMMENT ON INDEX idempotency_keys_expires_idx IS '按过期时间清理幂等缓存';
COMMENT ON INDEX security_events_created_idx IS '按时间清理/扫描安全事件';
COMMENT ON INDEX security_events_type_time_idx IS '按事件类型+时间查询';
COMMENT ON INDEX files_tenant_created_idx IS '租户文件列表键集分页';
COMMENT ON INDEX files_deleted_at_idx IS '已删除文件清理扫描';
COMMENT ON INDEX upload_sessions_owner_idx IS '上传者会话列表';
COMMENT ON INDEX upload_sessions_expires_idx IS '未完成会话过期清理';
COMMENT ON INDEX tasks_tenant_created_idx IS '任务列表键集分页';
COMMENT ON INDEX tasks_tenant_status_created_idx IS '按状态过滤任务列表';
COMMENT ON INDEX task_receipts_tenant_task_created_idx IS '任务回执时间线';
COMMENT ON INDEX sys_event_outbox_claim_idx IS '投递器抢占待发送事件';
COMMENT ON INDEX sys_event_outbox_tenant_created_idx IS '租户事件列表';
COMMENT ON INDEX sys_event_outbox_tenant_status_created_idx IS '租户+状态事件列表';
COMMENT ON INDEX sys_event_outbox_status_created_idx IS '按状态扫描 Outbox';
COMMENT ON INDEX sys_event_inbox_tenant_received_idx IS 'Inbox 接收时间线';
COMMENT ON INDEX sys_webhook_inbox_tenant_received_idx IS 'Webhook 接收时间线';
COMMENT ON INDEX notifications_tenant_user_created_idx IS '用户通知列表';
COMMENT ON INDEX notifications_tenant_user_status_created_idx IS '用户未读/已读通知';
COMMENT ON INDEX notifications_created_idx IS '通知全局时间索引（清理）';
COMMENT ON INDEX tenants_slug_uniq IS '租户 slug 大小写不敏感唯一';
COMMENT ON INDEX registration_pending_uniq IS '同租户待审用户名唯一';
COMMENT ON INDEX registration_tenant_status_time_idx IS '注册申请列表';
COMMENT ON INDEX roles_tenant_name_uniq IS '同租户角色名唯一（未删除）';
COMMENT ON INDEX roles_tenant_default_uniq IS '每租户至多一个默认角色';
COMMENT ON INDEX roles_tenant_order_idx IS '角色列表排序';
COMMENT ON INDEX permission_catalog_module_order_idx IS '功能点按模块排序';
COMMENT ON INDEX users_tenant_status_created_idx IS '用户管理列表键集分页';
COMMENT ON INDEX users_tenant_email_idx IS '按邮箱查找用户';
COMMENT ON INDEX audit_logs_tenant_target_time_idx IS '按目标查审计';
COMMENT ON INDEX audit_logs_tenant_action_time_idx IS '按动作查审计';
COMMENT ON INDEX audit_logs_tenant_actor_time_idx IS '按操作者查审计';
COMMENT ON INDEX casbin_rule_p_tenant_subject_idx IS '按租户+角色查 p 策略';
COMMENT ON INDEX casbin_rule_g_tenant_user_idx IS '按租户+用户查 g 绑定';
COMMENT ON INDEX users_tenant_subject_created_idx IS '按主体类型列用户';
COMMENT ON INDEX users_tenant_parent_idx IS '按上级查下级用户';
COMMENT ON INDEX users_tenant_external_ref_idx IS '按外部编号查用户';
COMMENT ON INDEX users_profile_gin_idx IS '扩展属性 JSONB GIN 检索';
COMMENT ON INDEX user_mfa_tenant_user_uniq IS '每用户一条 MFA 记录';
COMMENT ON INDEX user_mfa_tenant_enabled_idx IS '已开启 MFA 的用户扫描';
COMMENT ON INDEX user_mfa_challenge_jtis_tenant_used_idx IS '挑战 jti 使用记录查询/清理';
COMMENT ON INDEX user_external_tenant_provider_uid_uniq IS '同平台外部用户 ID 唯一';
COMMENT ON INDEX user_external_tenant_user_idx IS '用户的第三方绑定列表';
COMMENT ON INDEX user_external_tenant_provider_time_idx IS '按平台列绑定';
COMMENT ON INDEX platform_modules_feature_key_idx IS '按 Features 键反查模块';
COMMENT ON INDEX platform_release_items_module_idx IS '按模块反查发布钉选';
COMMENT ON INDEX user_status_logs_tenant_user_time_idx IS '按用户查生命周期状态流水';
COMMENT ON INDEX user_status_logs_tenant_time_idx IS '租户内生命周期流水时间线';
COMMENT ON INDEX users_frozen_until_idx IS '冻结到期自动解冻扫描';

-- 来源：0032_resource_schedule.sql
CREATE INDEX IF NOT EXISTS resource_schedule_logs_created_idx
    ON resource_schedule_logs (created_at DESC);

-- 来源：0034_telegram_notify.sql
CREATE INDEX IF NOT EXISTS telegram_notify_rules_tenant_idx
    ON telegram_notify_rules (tenant_id, event_key);

CREATE INDEX IF NOT EXISTS telegram_delivery_logs_tenant_created_idx
    ON telegram_delivery_logs (tenant_id, created_at DESC);

COMMENT ON INDEX telegram_notify_rules_tenant_idx IS '按租户读取 Telegram 操作规则';
COMMENT ON INDEX telegram_delivery_logs_tenant_created_idx IS '按租户查看最近 Telegram 投递';

-- 来源：0036_login_ip_locks.sql
CREATE INDEX IF NOT EXISTS login_ip_locks_tenant_until_idx
    ON login_ip_locks (tenant_id, locked_until)
    WHERE locked_until IS NOT NULL;

COMMENT ON INDEX login_ip_locks_tenant_until_idx IS '按租户查看仍有效的来源登录锁定';

-- 来源：0037_user_presence_and_deletion.sql
CREATE INDEX IF NOT EXISTS user_sessions_tenant_user_active_idx
    ON user_sessions (tenant_id, user_id, last_seen_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS user_sessions_tenant_expires_idx
    ON user_sessions (tenant_id, expires_at);

COMMENT ON INDEX user_sessions_tenant_user_active_idx IS '按租户与用户查看活跃会话及在线状态';
COMMENT ON INDEX user_sessions_tenant_expires_idx IS '按租户清理过期登录会话';

COMMIT;
