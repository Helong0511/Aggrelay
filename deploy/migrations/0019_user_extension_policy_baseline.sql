-- 阶段 9：用户扩展能力的 admin 策略基线与新增平台角色基础权限。
--
-- 0017 已在测试服务器应用且 migrate.Run 会校验已应用迁移的 SHA-256，
-- 因此阶段 9 的新权限点不能回写 0017，必须另开本迁移做幂等补齐。
-- ON CONFLICT DO NOTHING 保证管理员在权限矩阵里的自定义调整不会被覆盖。
-- 所有 (object, action) 都必须在 permission_catalog 中登记，杜绝幽灵策略。

BEGIN;

-- 1. 为 admin 补齐阶段 9 的 10 个权限点（与 0018 回填、app.go permitted() 一致）。
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-extensions',           'GET'),
    ('/api/v1/user-extensions',           'PUT'),
    ('/api/v1/user-mfa',                  'GET'),
    ('/api/v1/user-mfa',                  'POST'),
    ('/api/v1/user-mfa',                  'PUT'),
    ('/api/v1/user-mfa',                  'DELETE'),
    ('/api/v1/user-external-identities', 'GET'),
    ('/api/v1/user-external-identities', 'POST'),
    ('/api/v1/user-external-identities', 'PUT'),
    ('/api/v1/user-external-identities', 'DELETE')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- 2. 财务 / 营运 / 操作员三个平台角色获得最小只读基线。
--    它们是「平台用户的角色」，用于证明角色与 subject_type 正交；具体权限仍由管理员在矩阵中配置。
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', r.name, r.tenant_id::text, v.obj, v.act
FROM roles r
CROSS JOIN (VALUES
    ('/api/v1/files',         'GET'),
    ('/api/v1/tasks',         'GET'),
    ('/api/v1/notifications', 'GET'),
    ('/api/v1/events',        'GET')
) AS v(obj, act)
WHERE r.name IN ('finance', 'operations', 'operator')
  AND r.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM permission_catalog pc
      WHERE pc.object = v.obj AND pc.action = v.act
  )
ON CONFLICT DO NOTHING;

COMMIT;
