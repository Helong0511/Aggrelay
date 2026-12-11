-- ============================================================================
-- 0033 任务审批权限：验收与驳回单独授权，便于按模块勾选「审批」。
-- 已拥有任务操作权限的角色同步获得审批权限，避免升级后原有验收能力中断。
-- ============================================================================

BEGIN;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/tasks/approve', 'POST', 'tasks', '任务审批',
     '验收或驳回已提交的任务', true, 212, 'tasks:approve')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', src.v0, src.v1, '/api/v1/tasks/approve', 'POST'
FROM casbin_rule src
WHERE src.ptype = 'p'
  AND src.v2 = '/api/v1/tasks'
  AND src.v3 = 'POST'
  AND NOT EXISTS (
      SELECT 1 FROM casbin_rule c
      WHERE c.ptype = 'p' AND c.v0 = src.v0 AND c.v1 = src.v1
        AND c.v2 = '/api/v1/tasks/approve' AND c.v3 = 'POST'
  )
ON CONFLICT DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/tasks/approve', 'POST'
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = '/api/v1/tasks/approve' AND c.v3 = 'POST'
)
ON CONFLICT DO NOTHING;

COMMIT;
