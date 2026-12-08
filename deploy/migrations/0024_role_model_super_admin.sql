-- ============================================================================
-- 0024 角色模型定稿：超级管理员 / 管理员 / 财务 / 营运 / 操作员 / 代理 / 客户
--
-- 约定：
--   1. admin = 超级管理员，拥有最高权限；可查看任意用户谷歌验证密钥，
--      可重置任意用户密码 / 谷歌验证 / 恢复码（密码与恢复码仅存哈希，不可回看明文，
--      重置后一次性下发新口令或新恢复码）。
--   2. manager = 管理员；finance / operations / operator / agent / customer 为业务角色。
--   3. 历史 member / viewer 绑定迁移到 operator / customer 后软删除，避免双轨角色。
--   4. 注册审批默认角色改为 customer（客户）。
--   5. 新增 /api/v1/user-security 功能点，仅超级管理员获得查看与重置策略。
-- ============================================================================

BEGIN;

-- ----------------------------------------------------------------------------
-- 1. 角色元数据：升级 admin 显示名，补齐新角色，迁移默认角色
-- ----------------------------------------------------------------------------
UPDATE roles
SET display_name = '超级管理员',
    description = '内置超级管理员：全部模块、设置与任意用户安全凭据（谷歌验证密钥查看；密码/恢复码重置后一次性下发）',
    sort_order = 10,
    updated_at = NOW()
WHERE name = 'admin' AND deleted_at IS NULL;

INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, v.is_default, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('manager',    '管理员', '平台管理员：用户与业务配置，不含安全凭据明文查看', false, 20),
    ('finance',    '财务',   '财务角色：结算与对账相关只读/业务权限',           false, 30),
    ('operations', '营运',   '营运角色：日常运营与配置',                       false, 40),
    ('operator',   '操作员', '操作员：执行类操作',                             false, 50),
    ('agent',      '代理',   '下游代理（渠道）角色',                           false, 60),
    ('customer',   '客户',   '下游客户（商户）角色；注册审批默认角色',         true,  70)
) AS v(name, display_name, description, is_default, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = v.name AND r.deleted_at IS NULL
)
ON CONFLICT DO NOTHING;

-- 已有 finance/operations/operator：校正显示名与排序（幂等）
UPDATE roles SET display_name = '财务',   sort_order = 30, updated_at = NOW()
WHERE name = 'finance' AND deleted_at IS NULL AND (display_name <> '财务' OR sort_order <> 30);
UPDATE roles SET display_name = '营运',   sort_order = 40, updated_at = NOW()
WHERE name = 'operations' AND deleted_at IS NULL AND (display_name <> '营运' OR sort_order <> 40);
UPDATE roles SET display_name = '操作员', sort_order = 50, updated_at = NOW()
WHERE name = 'operator' AND deleted_at IS NULL AND (display_name <> '操作员' OR sort_order <> 50);

-- 默认角色：customer；取消 member 默认标记
UPDATE roles SET is_default = false, updated_at = NOW()
WHERE name = 'member' AND is_default = true AND deleted_at IS NULL;
UPDATE roles SET is_default = true, updated_at = NOW()
WHERE name = 'customer' AND deleted_at IS NULL AND is_default = false;

-- ----------------------------------------------------------------------------
-- 2. 历史绑定迁移：g 规则 member→operator，viewer→customer
-- ----------------------------------------------------------------------------
UPDATE casbin_rule AS g
SET v1 = 'operator'
WHERE g.ptype = 'g' AND g.v1 = 'member'
  AND NOT EXISTS (
      SELECT 1 FROM casbin_rule x
      WHERE x.ptype = 'g' AND x.v0 = g.v0 AND x.v1 = 'operator' AND x.v2 = g.v2
  );

UPDATE casbin_rule AS g
SET v1 = 'customer'
WHERE g.ptype = 'g' AND g.v1 = 'viewer'
  AND NOT EXISTS (
      SELECT 1 FROM casbin_rule x
      WHERE x.ptype = 'g' AND x.v0 = g.v0 AND x.v1 = 'customer' AND x.v2 = g.v2
  );

DELETE FROM casbin_rule WHERE ptype = 'g' AND v1 IN ('member', 'viewer');

-- 软删除历史内置角色（保留审计痕迹，不再出现在有效角色目录）
UPDATE roles
SET deleted_at = COALESCE(deleted_at, NOW()),
    is_default = false,
    description = '已弃用：请改用操作员/客户',
    updated_at = NOW()
WHERE name IN ('member', 'viewer') AND deleted_at IS NULL;

-- ----------------------------------------------------------------------------
-- 3. 功能点：超级管理员安全凭据查看 / 重置
-- ----------------------------------------------------------------------------
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/user-security', 'GET',    'userSecurity', '安全凭据查看',
     '超级管理员查看任意用户密码是否已设、谷歌验证密钥明文与恢复码剩余数（恢复码仅存哈希不可回看）', true, 840),
    ('/api/v1/user-security', 'PUT',    'userSecurity', '安全凭据重置',
     '超级管理员重置任意用户密码或重新签发恢复码（明文仅响应一次）；并抬升 security_epoch', true, 841),
    ('/api/v1/user-security', 'DELETE', 'userSecurity', '安全凭据清除',
     '超级管理员清除任意用户谷歌验证密钥、恢复码与绑定状态', true, 842)
ON CONFLICT (object, action) DO UPDATE
SET label = EXCLUDED.label,
    description = EXCLUDED.description,
    is_sensitive = EXCLUDED.is_sensitive,
    sort_order = EXCLUDED.sort_order,
    updated_at = NOW();

UPDATE permission_catalog
SET label = '谷歌验证码状态',
    description = '查看 TOTP 绑定状态（不含密钥明文；密钥明文见 user-security）',
    updated_at = NOW()
WHERE object = '/api/v1/user-mfa' AND action = 'GET';

-- ----------------------------------------------------------------------------
-- 4. Casbin：仅 admin 获得 user-security 全动作
-- ----------------------------------------------------------------------------
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-security', 'GET'),
    ('/api/v1/user-security', 'PUT'),
    ('/api/v1/user-security', 'DELETE')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- manager：业务管理基线（不含安全凭据明文查看）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'manager', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/files', 'GET'),
    ('/api/v1/files', 'POST'),
    ('/api/v1/files', 'PUT'),
    ('/api/v1/files', 'DELETE'),
    ('/api/v1/tasks', 'GET'),
    ('/api/v1/tasks', 'POST'),
    ('/api/v1/notifications', 'GET'),
    ('/api/v1/notifications', 'POST'),
    ('/api/v1/users', 'GET'),
    ('/api/v1/users', 'POST'),
    ('/api/v1/users', 'PUT'),
    ('/api/v1/registrations', 'GET'),
    ('/api/v1/registrations', 'POST'),
    ('/api/v1/events', 'GET'),
    ('/api/v1/user-extensions', 'GET'),
    ('/api/v1/user-extensions', 'PUT'),
    ('/api/v1/user-mfa', 'GET'),
    ('/api/v1/user-mfa', 'POST'),
    ('/api/v1/user-mfa', 'PUT'),
    ('/api/v1/user-mfa', 'DELETE'),
    ('/api/v1/user-external-identities', 'GET'),
    ('/api/v1/user-external-identities', 'POST'),
    ('/api/v1/user-external-identities', 'PUT'),
    ('/api/v1/user-external-identities', 'DELETE'),
    ('/api/v1/audit-logs', 'GET'),
    ('/api/v1/platform/modules', 'GET')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- agent / customer：下游最小只读基线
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

-- 策略版本抬升，促使运行中 Enforcer 重载
UPDATE casbin_policy_version SET version = version + 1, updated_at = NOW() WHERE id = 1;

COMMIT;
