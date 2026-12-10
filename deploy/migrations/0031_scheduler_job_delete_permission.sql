-- ============================================================================
-- 0031 定时任务删除权限：补齐 DELETE CRUD。
-- ============================================================================

BEGIN;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/scheduler/jobs', 'DELETE', 'system', '定时任务删除',
     '删除定时任务定义（执行记录级联删除）', true, 745, 'system:scheduler:delete')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/scheduler/jobs', 'DELETE'
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = '/api/v1/scheduler/jobs' AND c.v3 = 'DELETE'
)
ON CONFLICT DO NOTHING;

COMMIT;
