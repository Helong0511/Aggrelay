-- 阶段 4：安全事件表。
-- 认证失败与限流拒绝发生在解析租户之前，因此 tenant_id 允许为空，不伪造租户。
-- 仅记录安全事件元数据，禁止写入令牌、密码、哈希或请求体。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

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
    CONSTRAINT security_events_type_check CHECK (event_type IN ('auth.failure', 'ratelimit.reject')),
    CONSTRAINT security_events_route_check CHECK (char_length(route) <= 256)
);

-- 保留期清理按 created_at 扫描。
CREATE INDEX IF NOT EXISTS security_events_created_idx
    ON security_events (created_at);

-- 按事件类型做风险聚合与告警查询。
CREATE INDEX IF NOT EXISTS security_events_type_time_idx
    ON security_events (event_type, created_at DESC);

COMMIT;
