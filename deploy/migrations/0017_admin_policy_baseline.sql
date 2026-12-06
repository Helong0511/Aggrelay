-- 阶段 8：为新增的可配置接口补齐内置 admin 角色策略。
-- 0014 已应用且迁移文件禁止修改，因此新增权限点必须另开迁移，不能回写 0014。
-- 只做 ON CONFLICT DO NOTHING 幂等补齐，不覆盖管理员后续移除或自定义的策略。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/users', 'PUT'),
    ('/api/v1/authz/roles', 'PUT'),
    ('/api/v1/authz/permissions', 'PUT'),
    ('/api/v1/roles', 'GET'),
    ('/api/v1/roles', 'POST'),
    ('/api/v1/roles', 'PUT'),
    ('/api/v1/roles', 'DELETE'),
    ('/api/v1/permission-catalog', 'GET'),
    ('/api/v1/permission-catalog', 'PUT'),
    ('/api/v1/audit-logs', 'GET')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

COMMIT;
