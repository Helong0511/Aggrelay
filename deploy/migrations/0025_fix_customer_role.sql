-- ============================================================================
-- 0025 修复：customer 角色可能因「每租户唯一默认角色」约束在 0024 中插入失败。
-- 先清除旧默认（member），再幂等补齐 customer/manager/agent，最后把默认落到 customer。
-- ============================================================================

BEGIN;

UPDATE roles
SET is_default = false, updated_at = NOW()
WHERE is_default = true
  AND deleted_at IS NULL
  AND name <> 'customer';

INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, false, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('manager',  '管理员', '平台管理员：用户与业务配置，不含安全凭据明文查看', 20),
    ('agent',    '代理',   '下游代理（渠道）角色',                           60),
    ('customer', '客户',   '下游客户（商户）角色；注册审批默认角色',         70)
) AS v(name, display_name, description, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r
    WHERE r.tenant_id = t.id AND r.name = v.name AND r.deleted_at IS NULL
)
ON CONFLICT DO NOTHING;

UPDATE roles
SET display_name = '客户',
    description = '下游客户（商户）角色；注册审批默认角色',
    is_default = true,
    sort_order = 70,
    updated_at = NOW()
WHERE name = 'customer' AND deleted_at IS NULL;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', r.name, r.tenant_id::text, v.obj, v.act
FROM roles r
CROSS JOIN (VALUES
    ('/api/v1/files', 'GET'),
    ('/api/v1/tasks', 'GET'),
    ('/api/v1/notifications', 'GET'),
    ('/api/v1/notifications', 'POST')
) AS v(obj, act)
WHERE r.name IN ('agent', 'customer')
  AND r.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM permission_catalog pc WHERE pc.object = v.obj AND pc.action = v.act
  )
ON CONFLICT DO NOTHING;

UPDATE casbin_policy_version SET version = version + 1, updated_at = NOW() WHERE id = 1;

COMMIT;
