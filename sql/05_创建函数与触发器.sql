-- ============================================================================
-- Aggrelay 标准平台全量基线 · 05 创建函数与数据库事件（触发器）
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【事实源】deploy/migrations/0016 §1/§8 与 0018 §8：
--   0016 建立 aggrelay_set_updated_at() 并为 8 张表挂载 BEFORE UPDATE 触发器，
--   0018 复用同一函数再为 3 张新表挂载；本文件合并为 1 个函数 + 12 个事件。
--
-- 【PostgreSQL 的「事件」到底是什么】
--   1. DML 事件触发器（本文件实际启用）：BEFORE UPDATE FOR EACH ROW，统一维护 updated_at。
--      此前全库 0 个触发器，时间完全依赖应用层 UPDATE 手写，容易漂移。
--   2. DDL 事件触发器（CREATE EVENT TRIGGER）：PostgreSQL 支持，可审计建表/改表；
--      母版迁移未启用，本文件只给出注释模板，启用前必须单独评审（见文末）。
--   3. 定时任务（MySQL 的 CREATE EVENT）：PostgreSQL 内核没有等价物，需要 pg_cron 扩展
--      或外部调度器。母版把清理/保留期逻辑放在应用层后台 Worker，不用数据库定时任务：
--        · internal/idempotency/middleware.go      幂等键过期清理
--        · internal/audit/security.go             安全事件保留期清理
--        · internal/event/cleanup.go              Outbox / Inbox 终态清理
--        · internal/fileretention/retention.go   文件逻辑删除保留期与对象清理
--        · internal/upload/cleanup.go            过期上传会话清理
--      业务事件本身落在 sys_event_outbox / sys_event_inbox / sys_webhook_inbox 三张表，
--      由业务变更与事件写入同一事务保证「不丢事件」。
--   4. 大表分区的「按月建分区」定时事件同样是运维任务，模板见
--      deploy/migrations/0015_partitioning_template.sql.example（模板文件，不自动执行）。
--
-- 【幂等】CREATE OR REPLACE FUNCTION + DO 块内 DROP TRIGGER IF EXISTS 后重建。
-- ============================================================================

BEGIN;

-- ----------------------------------------------------------------------------
-- 1. 统一 updated_at 维护函数
-- ----------------------------------------------------------------------------
CREATE OR REPLACE FUNCTION aggrelay_set_updated_at()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

COMMENT ON FUNCTION aggrelay_set_updated_at() IS
    '统一 BEFORE UPDATE 事件：把 NEW.updated_at 置为数据库当前 UTC 时间';

-- 0027：拒绝篡改用户状态流水（不计入 updated_at 的 12 个表清单）
CREATE OR REPLACE FUNCTION aggrelay_reject_user_status_log_mutation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'user_status_logs 禁止修改或删除';
END;
$$;

COMMENT ON FUNCTION aggrelay_reject_user_status_log_mutation() IS
    'user_status_logs 追加写保护：拒绝 UPDATE/DELETE';

DROP TRIGGER IF EXISTS trg_user_status_logs_no_update ON user_status_logs;
CREATE TRIGGER trg_user_status_logs_no_update
    BEFORE UPDATE ON user_status_logs
    FOR EACH ROW EXECUTE FUNCTION aggrelay_reject_user_status_log_mutation();

DROP TRIGGER IF EXISTS trg_user_status_logs_no_delete ON user_status_logs;
CREATE TRIGGER trg_user_status_logs_no_delete
    BEFORE DELETE ON user_status_logs
    FOR EACH ROW EXECUTE FUNCTION aggrelay_reject_user_status_log_mutation();

-- ----------------------------------------------------------------------------
-- 2. 12 个 DML 事件（BEFORE UPDATE / FOR EACH ROW）
--    覆盖所有带 updated_at 列的表；无 updated_at 的表（如 files、audit_logs、
--    notifications、sys_*、upload_parts、task_receipts）不挂载，避免误改列。
-- ----------------------------------------------------------------------------
DO $$
DECLARE
    target TEXT;
BEGIN
    FOREACH target IN ARRAY ARRAY[
        'users', 'tenants', 'registration_requests', 'tasks',
        'upload_sessions', 'roles', 'permission_catalog', 'casbin_rule',
        'user_mfa', 'external_identity_providers', 'user_external_identities',
        'platform_modules'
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

DROP TRIGGER IF EXISTS trg_telegram_settings_updated_at ON telegram_settings;
CREATE TRIGGER trg_telegram_settings_updated_at
    BEFORE UPDATE ON telegram_settings
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

DROP TRIGGER IF EXISTS trg_telegram_notify_rules_updated_at ON telegram_notify_rules;
CREATE TRIGGER trg_telegram_notify_rules_updated_at
    BEFORE UPDATE ON telegram_notify_rules
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

COMMIT;

-- ----------------------------------------------------------------------------
-- 3. 可选：DDL 事件触发器模板（母版默认不启用，启用前需评审）
--    PostgreSQL 的 CREATE EVENT TRIGGER 监听 ddl_command_start / ddl_command_end，
--    可用于把「谁在什么时候改了表结构」写进独立审计表。母版迁移没有这套对象和表，
--    因此下面全部保持注释状态；若派生平台需要，必须另开迁移、另建审计表并重跑门禁。
--
-- CREATE TABLE IF NOT EXISTS ddl_audit (
--     id BIGSERIAL PRIMARY KEY,
--     event TEXT NOT NULL,
--     tag TEXT NOT NULL,
--     object_identity TEXT NOT NULL,
--     session_user TEXT NOT NULL,
--     occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
-- );
--
-- CREATE OR REPLACE FUNCTION aggrelay_log_ddl()
-- RETURNS event_trigger LANGUAGE plpgsql AS $fn$
-- BEGIN
--     INSERT INTO ddl_audit (event, tag, object_identity, session_user)
--     VALUES (TG_EVENT, TG_TAG, COALESCE(pg_event_trigger_ddl_commands()::text, ''), session_user);
-- END;
-- $fn$;
--
-- CREATE EVENT TRIGGER trg_aggrelay_ddl_audit
--     ON ddl_command_end
--     EXECUTE FUNCTION aggrelay_log_ddl();
--
-- 4. 可选：pg_cron 定时事件模板（母版默认不启用，需要额外扩展与超级用户授权）
--    CREATE EXTENSION IF NOT EXISTS pg_cron;
--    SELECT cron.schedule('aggrelay-cleanup', '*/15 * * * *',
--        $$DELETE FROM idempotency_keys WHERE expires_at < now()$$);
--    注意：母版由应用层 Worker 执行清理，启用 pg_cron 会造成「双写清理」，
--    必须先停用对应 Worker，并补齐幂等、锁与可观测性设计。
-- ----------------------------------------------------------------------------
