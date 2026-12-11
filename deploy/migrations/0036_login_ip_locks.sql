-- ============================================================================
-- 0036 不存在用户连续登录失败时，按来源 IP 临时锁定。
-- ============================================================================

BEGIN;

CREATE TABLE IF NOT EXISTS login_ip_locks (
    tenant_id UUID NOT NULL,
    client_ip INET NOT NULL,
    failed_login_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    PRIMARY KEY (tenant_id, client_ip),
    CONSTRAINT login_ip_locks_failed_check CHECK (failed_login_attempts >= 0)
);

CREATE INDEX IF NOT EXISTS login_ip_locks_tenant_until_idx
    ON login_ip_locks (tenant_id, locked_until)
    WHERE locked_until IS NOT NULL;

COMMENT ON TABLE login_ip_locks IS '不存在用户连续登录失败后的来源 IP 临时锁定';
COMMENT ON COLUMN login_ip_locks.tenant_id IS '租户 UUID';
COMMENT ON COLUMN login_ip_locks.client_ip IS '登录来源地址';
COMMENT ON COLUMN login_ip_locks.failed_login_attempts IS '连续失败次数';
COMMENT ON COLUMN login_ip_locks.locked_until IS '临时锁定截止时间';

COMMIT;
