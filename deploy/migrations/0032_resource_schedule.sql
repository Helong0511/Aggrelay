-- ============================================================================
-- 0032 资源动态匹配调度日志与查看权限。
-- ============================================================================

BEGIN;

CREATE TABLE IF NOT EXISTS resource_schedule_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile TEXT NOT NULL,
    direction TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    trigger_snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
    before_alloc JSONB NOT NULL DEFAULT '{}'::jsonb,
    after_alloc JSONB NOT NULL DEFAULT '{}'::jsonb,
    applied JSONB NOT NULL DEFAULT '[]'::jsonb,
    effect JSONB NOT NULL DEFAULT '{}'::jsonb,
    rolled_back BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT resource_schedule_logs_profile_len CHECK (octet_length(profile) BETWEEN 1 AND 64),
    CONSTRAINT resource_schedule_logs_direction_len CHECK (octet_length(direction) BETWEEN 1 AND 64),
    CONSTRAINT resource_schedule_logs_reason_len CHECK (octet_length(reason) <= 500)
);

CREATE INDEX IF NOT EXISTS resource_schedule_logs_created_idx
    ON resource_schedule_logs (created_at DESC);

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/system/resource-schedule', 'GET', 'system', '资源调度查看',
     '查看实时资源负载、当前倾斜配额与调度日志', false, 715, 'system:resource:read')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/system/resource-schedule', 'GET'
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = '/api/v1/system/resource-schedule' AND c.v3 = 'GET'
)
ON CONFLICT DO NOTHING;

COMMIT;
