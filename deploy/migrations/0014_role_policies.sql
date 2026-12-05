-- 阶段 7：内置角色权限基线。
-- 为每个租户补齐 admin / member / viewer 三个角色在各功能模块上应有的操作，
-- 避免出现「角色存在但没有任何权限」或「模块缺少某个操作」的情况。
-- 使用 ON CONFLICT DO NOTHING 幂等写入，不覆盖管理员后续的自定义调整。

BEGIN;

-- admin：全部模块与操作
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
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
    ('/api/v1/registrations', 'GET'),
    ('/api/v1/registrations', 'POST'),
    ('/api/v1/authz/roles', 'GET'),
    ('/api/v1/authz/roles', 'POST'),
    ('/api/v1/authz/roles', 'DELETE'),
    ('/api/v1/authz/permissions', 'GET'),
    ('/api/v1/authz/permissions', 'POST'),
    ('/api/v1/authz/permissions', 'DELETE'),
    ('/api/v1/events', 'GET'),
    ('/api/v1/events', 'POST'),
    ('/api/v1/metrics', 'GET')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

-- member：文件、任务、通知的读写（不含用户与权限管理）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'member', t.id::text, v.obj, v.act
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
    -- 创建任务时选择负责人需要读取用户下拉选项，不包含用户管理操作
    ('/api/v1/users', 'GET')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

-- viewer：只读（文件与任务），仅允许把通知标记为已读
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'viewer', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/files', 'GET'),
    ('/api/v1/tasks', 'GET'),
    ('/api/v1/notifications', 'GET'),
    ('/api/v1/notifications', 'POST')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

COMMIT;
