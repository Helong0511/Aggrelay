-- ============================================================================
-- 0028 冻结到期自动解冻：局部索引 + Scheduler 任务登记
-- 说明：
--   1. Handler 为进程内白名单 system.userlife.unfreeze_expired。
--   2. 默认每 5 分钟扫描；可在管理台启停或改 Cron。
-- ============================================================================

BEGIN;

CREATE INDEX IF NOT EXISTS users_frozen_until_idx
    ON users (status_until ASC, id ASC)
    WHERE status = 'frozen' AND status_until IS NOT NULL AND deleted_at IS NULL;

INSERT INTO scheduler_jobs (job_key, name, cron_expr, handler_key, enabled, timeout_seconds, description, module_code)
VALUES
    ('system.userlife.unfreeze_expired', '冻结到期自动解冻', '*/5 * * * *',
     'system.userlife.unfreeze_expired', true, 120,
     '扫描 status=frozen 且 status_until 已到期的账户并自动解冻（写流水并抬升 security_epoch）',
     'system.scheduler')
ON CONFLICT (job_key) DO NOTHING;

COMMIT;
