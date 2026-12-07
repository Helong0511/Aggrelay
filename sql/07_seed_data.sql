-- ============================================================================
-- Aggrelay 标准平台全量基线 · 07 初始化数据
-- 目标 PostgreSQL 16 / UTF-8 / UTC。
--
-- 【事实源】下列 INSERT 语句逐字取自 deploy/migrations/0014 / 0016 / 0017 / 0018 / 0019，
--   按依赖顺序重排：tenants → roles → permission_catalog → providers → casbin_rule。
-- 【与「迁移安装」的唯一差别】增量迁移的 0013 只从已有 users 回填租户，全新空库不会
--   自动生成租户，进而 0014/0017/0019 的租户维度策略也不会生成。本基线面向标准全新安装，
--   显式插入首个租户，使角色元数据与 admin 策略基线开箱即用；结构本身与迁移完全一致。
-- 【不内置账号】不插入任何用户或口令。首个管理员必须用 aggrelay-bootstrap 命令创建，
--   因为它生成密码哈希、绑定 g 规则并写入 admin 策略，SQL 里不能手写哈希。
-- 【幂等】全部 ON CONFLICT DO NOTHING / WHERE NOT EXISTS；可重复执行。
-- 【多租户】roles 与 casbin_rule 的 INSERT 均 FROM tenants t CROSS JOIN (VALUES ...)，
--   新增租户后重跑本文件即可为该租户补齐角色与策略基线，不覆盖管理员自定义授权。
-- ============================================================================

\set ON_ERROR_STOP on

-- 首个租户标识：可通过 psql -v tenant_id=<UUID> -v tenant_slug=<slug> 覆盖。
-- 默认值仅为示例（RFC 4122 形式，不是真实凭据），生产环境必须替换为自己的 UUID。
\if :{?tenant_id}
\else
  \set tenant_id '00000000-0000-0000-0000-000000000001'
\endif
\if :{?tenant_slug}
\else
  \set tenant_slug 'default'
\endif

BEGIN;

-- ----------------------------------------------------------------------------
-- 0. 首个租户（标准安装补齐；增量迁移安装需自行执行这一步）
-- ----------------------------------------------------------------------------
INSERT INTO tenants (id, slug, name)
VALUES (:'tenant_id'::uuid, :'tenant_slug', '默认组织')
ON CONFLICT DO NOTHING;

-- ----------------------------------------------------------------------------
-- 1. 角色元数据（0016 三个内置角色 + 0018 三个平台侧业务角色）
--    财务 / 营运 / 操作员是「平台用户的角色」，不是用户类型；不设默认角色。
-- ----------------------------------------------------------------------------
-- 来源：0016 / 0018
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, v.is_default, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('admin',  '管理员', '内置超级管理员，拥有全部模块与设置权限', true,  false, 10),
    ('member', '成员',   '内置普通成员，注册审批默认分配的角色',   true,  true,  20),
    ('viewer', '只读',   '内置只读角色，仅可查看业务数据',         true,  false, 30)
) AS v(name, display_name, description, is_system, is_default, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = v.name
)
ON CONFLICT DO NOTHING;

-- 来源：0016 / 0018
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, false, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('finance',    '财务',   '平台侧财务角色，负责结算与对账相关功能', 40),
    ('operations', '营运',   '平台侧营运角色，负责日常运营与配置',     50),
    ('operator',   '操作员', '平台侧操作员角色，负责执行类操作',       60)
) AS v(name, display_name, description, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = v.name
)
ON CONFLICT DO NOTHING;

-- ----------------------------------------------------------------------------
-- 2. 功能点清单（0016 共 30 条 + 0018 共 10 条 = 40 条）
--    与 internal/app/app.go permitted()、web/src/config/permission-catalog.js、
--    internal/bootstrap/bootstrap.go 四处同源；enabled 只控制展示，不是授权开关。
-- ----------------------------------------------------------------------------

-- 来源：0016 / 0018
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/files',              'GET',    'files',             '文件列表',     '查看租户内文件元数据',                 false, 110),
    ('/api/v1/files',              'POST',   'files',             '文件上传',     '上传新文件或合并分片',                 false, 111),
    ('/api/v1/files',              'PUT',    'files',             '分片上传',     '写入分片内容',                         false, 112),
    ('/api/v1/files',              'DELETE', 'files',             '文件删除',     '逻辑删除文件元数据',                   false, 113),
    ('/api/v1/tasks',              'GET',    'tasks',             '任务查看',     '查看任务与回执',                       false, 210),
    ('/api/v1/tasks',              'POST',   'tasks',             '任务操作',     '创建、回执、验收、驳回与取消任务',      false, 211),
    ('/api/v1/notifications',      'GET',    'notifications',     '通知查看',     '查看个人通知',                         false, 310),
    ('/api/v1/notifications',      'POST',   'notifications',     '通知已读',     '标记通知为已读',                       false, 311),
    ('/api/v1/users',              'GET',    'users',             '用户列表',     '查看租户内用户',                       false, 410),
    ('/api/v1/users',              'POST',   'users',             '用户创建',     '创建用户与审批注册',                   true,  411),
    ('/api/v1/users',              'PUT',    'users',             '用户设置',     '修改用户资料、状态与重置密码',          true,  412),
    ('/api/v1/registrations',      'GET',    'registrationReview', '注册审核查看', '查看注册申请列表',                     false, 510),
    ('/api/v1/registrations',      'POST',   'registrationReview', '注册审核处理', '通过或驳回注册申请',                   true,  511),
    ('/api/v1/authz/roles',        'GET',    'permissions',       '角色绑定查看', '查看用户角色绑定',                     false, 610),
    ('/api/v1/authz/roles',        'POST',   'permissions',       '角色绑定',     '为用户绑定角色',                       true,  611),
    ('/api/v1/authz/roles',        'PUT',    'permissions',       '角色批量设置', '事务化批量设置用户角色',                true,  612),
    ('/api/v1/authz/roles',        'DELETE', 'permissions',       '角色解绑',     '解除用户角色绑定',                     true,  613),
    ('/api/v1/authz/permissions',  'GET',    'permissions',       '权限策略查看', '查看角色权限策略',                     false, 620),
    ('/api/v1/authz/permissions',  'POST',   'permissions',       '权限授予',     '为角色新增单条权限',                   true,  621),
    ('/api/v1/authz/permissions',  'PUT',    'permissions',       '权限批量设置', '事务化批量替换角色权限',                true,  622),
    ('/api/v1/authz/permissions',  'DELETE', 'permissions',       '权限撤销',     '撤销角色单条权限',                     true,  623),
    ('/api/v1/events',             'GET',    'events',            '事件查看',     '查看 Outbox 事件',                     false, 710),
    ('/api/v1/events',             'POST',   'events',            '事件重试',     '人工重试死信事件',                     false, 711),
    ('/api/v1/roles',              'GET',    'permissions',       '角色定义查看', '查看角色元数据与统计',                 false, 630),
    ('/api/v1/roles',              'POST',   'permissions',       '角色定义新增', '创建租户自定义角色',                   true,  631),
    ('/api/v1/roles',              'PUT',    'permissions',       '角色定义修改', '修改角色显示名、说明与排序',            true,  632),
    ('/api/v1/roles',              'DELETE', 'permissions',       '角色定义删除', '删除未被引用的自定义角色',              true,  633),
    ('/api/v1/permission-catalog', 'GET',    'permissions',       '功能清单查看', '查看可配置功能点',                     false, 640),
    ('/api/v1/permission-catalog', 'PUT',    'permissions',       '功能清单设置', '修改功能点标签、说明与展示开关',        true,  641),
    ('/api/v1/audit-logs',         'GET',    'permissions',       '审计日志查看', '查询设置变更与授权变更留痕',            false, 650)
ON CONFLICT (object, action) DO NOTHING;

-- 来源：0016 / 0018
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/user-extensions',           'GET',    'userExtensions',      '用户扩展查看',     '查看主体类型、扩展属性与平台目录',         false, 810),
    ('/api/v1/user-extensions',           'PUT',    'userExtensions',      '用户扩展设置',     '设置主体类型、上级、外部编号与扩展属性',   true,  811),
    ('/api/v1/user-mfa',                  'GET',    'userMfa',             '谷歌验证码查看',   '查看 TOTP 状态（不含密钥）',               true,  820),
    ('/api/v1/user-mfa',                  'POST',   'userMfa',             '谷歌验证码生成验证', '生成密钥、首次绑定验证与日常验证',        true,  821),
    ('/api/v1/user-mfa',                  'PUT',    'userMfa',             '谷歌验证码开关',   '开启或关闭谷歌验证码',                     true,  822),
    ('/api/v1/user-mfa',                  'DELETE', 'userMfa',             '谷歌验证码重置',   '清除密钥、恢复码与绑定状态',               true,  823),
    ('/api/v1/user-external-identities', 'GET',    'externalIdentity',    '第三方账号查看',   '查看用户绑定的其它平台账号',               false, 830),
    ('/api/v1/user-external-identities', 'POST',   'externalIdentity',    '第三方账号绑定',   '登记其它平台授权登录信息',                 true,  831),
    ('/api/v1/user-external-identities', 'PUT',    'externalIdentity',    '第三方账号设置',   '修改外部账号资料与状态',                   true,  832),
    ('/api/v1/user-external-identities', 'DELETE', 'externalIdentity',    '第三方账号解绑',   '撤销其它平台账号绑定',                     true,  833)
ON CONFLICT (object, action) DO NOTHING;

-- ----------------------------------------------------------------------------
-- 3. 其它平台授权登录目录（0018 共 6 条）
--    端点一律使用 RFC 2606 保留示例域 example.com；真实地址由派生平台在配置中注入，
--    client_id / client_secret / access_token 绝不入库。
-- ----------------------------------------------------------------------------

-- 来源：0018
INSERT INTO external_identity_providers
    (name, display_name, protocol, authorization_endpoint, token_endpoint,
     userinfo_endpoint, issuer, is_system, sort_order)
VALUES
    ('google',   'Google',       'oidc',   'https://auth.example.com/authorize', 'https://auth.example.com/token', 'https://auth.example.com/userinfo', 'https://accounts.example.com', true, 10),
    ('github',   'GitHub',       'oauth2', 'https://auth.example.com/login/oauth/authorize', 'https://auth.example.com/login/oauth/access_token', 'https://api.example.com/user', '', true, 20),
    ('wechat',   '微信',          'oauth2', 'https://auth.example.com/connect/qrconnect', 'https://auth.example.com/sns/oauth2/access_token', 'https://auth.example.com/sns/userinfo', '', true, 30),
    ('dingtalk', '钉钉',          'oauth2', 'https://auth.example.com/sns/authorize', 'https://auth.example.com/sns/token', 'https://auth.example.com/sns/userinfo', '', true, 40),
    ('alipay',   '支付宝',        'oauth2', 'https://auth.example.com/publicapp/authorize', 'https://auth.example.com/system/oauth2/token', 'https://auth.example.com/userinfo/share', '', true, 50),
    ('custom',   '自定义平台',    'oauth2', '', '', '', '', false, 900)
ON CONFLICT (name) DO NOTHING;

-- ----------------------------------------------------------------------------
-- 4. Casbin 策略基线（0014 + 0017 + 0019）
--    p 规则：v0=角色, v1=租户, v2=对象, v3=动作；唯一索引 casbin_rule_unique_idx 去重。
--    管理员后续在权限矩阵中的自定义调整不会被 ON CONFLICT DO NOTHING 覆盖。
--    用户角色绑定（g 规则）由 aggrelay-bootstrap 或管理接口写入，本文件不伪造。
-- ----------------------------------------------------------------------------

-- 来源：0014 / 0017 / 0019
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

-- 来源：0014 / 0017 / 0019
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

-- 来源：0014 / 0017 / 0019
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

-- 来源：0014 / 0017 / 0019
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

-- 来源：0014 / 0017 / 0019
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

-- 来源：0014 / 0017 / 0019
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
