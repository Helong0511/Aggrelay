-- ============================================================================
-- 0027 用户生命周期：扩展账户状态、状态元数据列、不可篡改流水与权限点
--
-- 约定：
--   1. 保留 active/disabled/locked 语义，加法扩展 pending/frozen/closing/closed。
--   2. locked_until 仍是登录失败临时锁，不因失败自动改写 status。
--   3. user_status_logs 仅追加写入；触发器拒绝 UPDATE/DELETE。
--   4. 权限点纯 additive；admin 基线 ON CONFLICT DO NOTHING。
-- ============================================================================

BEGIN;

-- ----------------------------------------------------------------------------
-- 1. 扩展 users.status 枚举（保留旧值）
-- ----------------------------------------------------------------------------
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users ADD CONSTRAINT users_status_check
    CHECK (status IN ('active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked'));

-- ----------------------------------------------------------------------------
-- 2. 生命周期元数据列（不覆盖 status）
-- ----------------------------------------------------------------------------
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_remark TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_until TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_changed_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS status_changed_by UUID;
ALTER TABLE users ADD COLUMN IF NOT EXISTS close_requested_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS close_requested_by UUID;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_reason_check;
ALTER TABLE users ADD CONSTRAINT users_status_reason_check
    CHECK (octet_length(status_reason) <= 500);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_remark_check;
ALTER TABLE users ADD CONSTRAINT users_status_remark_check
    CHECK (octet_length(status_remark) <= 2000);

COMMENT ON COLUMN users.status IS '账号生命周期：active/pending/frozen/disabled/closing/closed/locked';
COMMENT ON COLUMN users.status_reason IS '当前状态原因（对外可脱敏）';
COMMENT ON COLUMN users.status_remark IS '当前状态内部备注';
COMMENT ON COLUMN users.status_until IS '冻结等状态的到期时间；不同于 locked_until';
COMMENT ON COLUMN users.status_changed_at IS '最近一次生命周期变更时间';
COMMENT ON COLUMN users.status_changed_by IS '最近一次生命周期变更操作人';
COMMENT ON COLUMN users.close_requested_at IS '进入注销中的时间';
COMMENT ON COLUMN users.close_requested_by IS '提交注销的操作人';

-- ----------------------------------------------------------------------------
-- 3. 状态变更流水（追加写）
-- ----------------------------------------------------------------------------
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

CREATE INDEX IF NOT EXISTS user_status_logs_tenant_user_time_idx
    ON user_status_logs (tenant_id, user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS user_status_logs_tenant_time_idx
    ON user_status_logs (tenant_id, created_at DESC);

COMMENT ON TABLE user_status_logs IS '用户生命周期状态变更流水；禁止业务侧修改或删除';

CREATE OR REPLACE FUNCTION aggrelay_reject_user_status_log_mutation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'user_status_logs 禁止修改或删除';
END;
$$;

DROP TRIGGER IF EXISTS trg_user_status_logs_no_update ON user_status_logs;
CREATE TRIGGER trg_user_status_logs_no_update
    BEFORE UPDATE ON user_status_logs
    FOR EACH ROW EXECUTE FUNCTION aggrelay_reject_user_status_log_mutation();

DROP TRIGGER IF EXISTS trg_user_status_logs_no_delete ON user_status_logs;
CREATE TRIGGER trg_user_status_logs_no_delete
    BEFORE DELETE ON user_status_logs
    FOR EACH ROW EXECUTE FUNCTION aggrelay_reject_user_status_log_mutation();

-- ----------------------------------------------------------------------------
-- 4. 功能点与 admin / manager 策略基线
-- ----------------------------------------------------------------------------
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/user-lifecycle', 'GET', 'userLifecycle', '账户状态查看',
     '查看用户生命周期状态与变更记录', false, 850, 'system:user:lifecycle:read'),
    ('/api/v1/user-lifecycle/freeze', 'POST', 'userLifecycle', '冻结账户',
     '冻结用户账户并可设置冻结期限', true, 851, 'system:user:lifecycle:freeze'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST', 'userLifecycle', '解除冻结',
     '解除用户冻结状态', true, 852, 'system:user:lifecycle:unfreeze'),
    ('/api/v1/user-lifecycle/disable', 'POST', 'userLifecycle', '禁用账户',
     '禁用用户账户', true, 853, 'system:user:lifecycle:disable'),
    ('/api/v1/user-lifecycle/restore', 'POST', 'userLifecycle', '恢复账户',
     '恢复禁用或锁定账户（不含已注销）', true, 854, 'system:user:lifecycle:restore'),
    ('/api/v1/user-lifecycle/lock', 'POST', 'userLifecycle', '锁定账户',
     '管理员锁定用户账户', true, 855, 'system:user:lifecycle:lock'),
    ('/api/v1/user-lifecycle/close', 'POST', 'userLifecycle', '注销申请处理',
     '提交或取消账户注销流程', true, 856, 'system:user:lifecycle:close'),
    ('/api/v1/user-lifecycle/close-confirm', 'POST', 'userLifecycle', '确认注销',
     '确认完成账户注销（极高风险）', true, 857, 'system:user:lifecycle:close_confirm'),
    ('/api/v1/user-lifecycle/restore-closed', 'POST', 'userLifecycle', '恢复已注销账户',
     '受控恢复已注销账户（极高风险）', true, 858, 'system:user:lifecycle:restore_closed')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-lifecycle', 'GET'),
    ('/api/v1/user-lifecycle/freeze', 'POST'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST'),
    ('/api/v1/user-lifecycle/disable', 'POST'),
    ('/api/v1/user-lifecycle/restore', 'POST'),
    ('/api/v1/user-lifecycle/lock', 'POST'),
    ('/api/v1/user-lifecycle/close', 'POST'),
    ('/api/v1/user-lifecycle/close-confirm', 'POST'),
    ('/api/v1/user-lifecycle/restore-closed', 'POST')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'manager', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-lifecycle', 'GET'),
    ('/api/v1/user-lifecycle/freeze', 'POST'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST'),
    ('/api/v1/user-lifecycle/lock', 'POST')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

UPDATE casbin_policy_version SET version = version + 1, updated_at = now() WHERE id = 1;

COMMIT;
