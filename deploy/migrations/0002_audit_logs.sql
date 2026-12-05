-- 阶段 4：初始化审计日志表。
-- 审计日志与运行日志分离，仅记录谁、何时、对什么、做了什么与结果。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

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
    CONSTRAINT audit_logs_result_check CHECK (result IN ('success', 'failure'))
);

CREATE INDEX IF NOT EXISTS audit_logs_tenant_time_idx
    ON audit_logs (tenant_id, created_at DESC);

COMMIT;
