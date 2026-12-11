-- ============================================================================
-- 0035 超级管理员查看并解除临时登录锁定。
-- ============================================================================

BEGIN;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/users/login-locks', 'GET', 'users', '临时登录锁定查看',
     '查看因登录失败被暂时锁定的账户', false, 120, 'users:login-lock:read'),
    ('/api/v1/users/login-unlock', 'POST', 'users', '解除临时登录锁定',
     '超级管理员解除账户的临时登录锁定', true, 121, 'users:login-lock:unlock')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/users/login-locks', 'GET'),
    ('/api/v1/users/login-unlock', 'POST')
) AS v(obj, act)
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = v.obj AND c.v3 = v.act
)
ON CONFLICT DO NOTHING;

COMMIT;
