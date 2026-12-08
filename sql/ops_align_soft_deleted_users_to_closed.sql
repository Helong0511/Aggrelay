-- ============================================================================
-- 运维可选脚本：将历史软删用户对齐为 closed（L-UL-08）
--
-- 默认策略不做该对齐；仅在合规/审计明确要求时，由 DBA 手工执行。
-- 执行前务必备份；本脚本不进入 deploy/migrations，也不由 install.sql 引用。
-- ============================================================================

BEGIN;

-- 仅处理：已软删、且尚未标记为 closed 的行。
UPDATE users
SET status = 'closed',
    status_reason = CASE
        WHEN status_reason = '' THEN '历史软删对齐为已注销'
        ELSE status_reason
    END,
    status_changed_at = COALESCE(status_changed_at, deleted_at, now()),
    updated_at = now()
WHERE deleted_at IS NOT NULL
  AND status <> 'closed';

-- 检查结果（执行后人工确认）
-- SELECT status, COUNT(*) FROM users WHERE deleted_at IS NOT NULL GROUP BY status;

COMMIT;
