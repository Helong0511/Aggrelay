-- ============================================================================
-- Aggrelay 标准平台全量基线 · 07 初始化数据
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【事实源】INSERT 与 deploy/migrations/0014 / 0016 / 0017 / 0018 / 0019 / 0023 / 0024 对齐。
-- 【角色模型（暂定）】
--   admin      = 超级管理员（最高权限：任意用户谷歌验证密钥查看；密码/恢复码重置后一次性下发）
--   manager    = 管理员
--   finance    = 财务
--   operations = 营运
--   operator   = 操作员
--   agent      = 代理（下游渠道）
--   customer   = 客户（下游商户；注册审批默认角色）
-- 【安全边界】
--   密码只存哈希，永不入库明文，亦不可回看；超级管理员可重置并一次性返回新口令。
--   谷歌验证共享密钥密文可解密查看（仅 admin + /api/v1/user-security GET）。
--   恢复码只存哈希，不可回看；超级管理员可重新签发并一次性返回明文。
-- 【与「迁移安装」的唯一差别】本基线显式插入首个租户；增量迁移的 0013 只从 users 回填。
-- 【不内置账号】首个超级管理员必须用 aggrelay-bootstrap 创建（禁止手写密码哈希）。
-- 【幂等】全部 ON CONFLICT DO NOTHING / WHERE NOT EXISTS；可重复执行。
-- ============================================================================

\set ON_ERROR_STOP on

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
-- 0. 首个租户
-- ----------------------------------------------------------------------------
INSERT INTO tenants (id, slug, name)
VALUES (:'tenant_id'::uuid, :'tenant_slug', '默认组织')
ON CONFLICT DO NOTHING;

-- ----------------------------------------------------------------------------
-- 1. 七角色元数据（系统内置；customer 为注册默认）
-- ----------------------------------------------------------------------------
-- 【超级管理员角色】name 固定为 admin，display_name 固定为「超级管理员」。
--   此处只创建「角色定义」与后续 p 策略；「超级管理员用户账号」见 09_创建超级管理员.sql
--   或 aggrelay-bootstrap（禁止在本文件写入口令哈希）。
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, 'admin', '超级管理员',
       '内置超级管理员：全部模块与任意用户安全凭据（谷歌验证密钥查看；密码/恢复码重置后一次性下发）',
       true, false, 10
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = 'admin' AND r.deleted_at IS NULL
)
ON CONFLICT DO NOTHING;

-- 其余六个内置业务角色
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id, v.name, v.display_name, v.description, true, v.is_default, v.sort_order
FROM tenants t
CROSS JOIN (VALUES
    ('manager',    '管理员', '平台管理员：用户与业务配置，不含安全凭据明文查看', false, 20),
    ('finance',    '财务',   '财务角色：结算与对账相关权限',                   false, 30),
    ('operations', '营运',   '营运角色：日常运营与配置',                       false, 40),
    ('operator',   '操作员', '操作员：执行类操作',                             false, 50),
    ('agent',      '代理',   '下游代理（渠道）角色',                           false, 60),
    ('customer',   '客户',   '下游客户（商户）角色；注册审批默认分配',         true,  70)
) AS v(name, display_name, description, is_default, sort_order)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r WHERE r.tenant_id = t.id AND r.name = v.name AND r.deleted_at IS NULL
)
ON CONFLICT DO NOTHING;

-- ----------------------------------------------------------------------------
-- 2. 功能点清单（0016×30 + 0018×10 + 0023×1 + 0024×3 + 0026×9 + 0027×9 = 62）
-- ----------------------------------------------------------------------------
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/files',              'GET',    'files',             '文件列表',     '查看租户内文件元数据',                 false, 110),
    ('/api/v1/files',              'POST',   'files',             '文件上传',     '上传新文件或合并分片',                 false, 111),
    ('/api/v1/files',              'PUT',    'files',             '分片上传',     '写入分片内容',                         false, 112),
    ('/api/v1/files',              'DELETE', 'files',             '文件删除',     '逻辑删除文件元数据',                   false, 113),
    ('/api/v1/tasks',              'GET',    'tasks',             '任务查看',     '查看任务与回执',                       false, 210),
    ('/api/v1/tasks',              'POST',   'tasks',             '任务操作',     '创建、回执、验收、驳回与取消任务',      false, 211),
    ('/api/v1/tasks/approve',      'POST',   'tasks',             '任务审批',     '验收或驳回已提交的任务',               true,  212),
    ('/api/v1/notifications',      'GET',    'notifications',     '通知查看',     '查看个人通知',                         false, 310),
    ('/api/v1/notifications',      'POST',   'notifications',     '通知已读',     '标记通知为已读',                       false, 311),
    ('/api/v1/users',              'GET',    'users',             '用户列表',     '查看租户内用户',                       false, 410),
    ('/api/v1/users',              'POST',   'users',             '用户创建',     '创建用户与审批注册、重置密码',         true,  411),
    ('/api/v1/users',              'PUT',    'users',             '用户设置',     '修改用户资料与状态',                   true,  412),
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

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/user-extensions',           'GET',    'userExtensions',   '用户扩展查看',       '查看主体类型、扩展属性与平台目录',         false, 810),
    ('/api/v1/user-extensions',           'PUT',    'userExtensions',   '用户扩展设置',       '设置主体类型、上级、外部编号与扩展属性',   true,  811),
    ('/api/v1/user-mfa',                  'GET',    'userMfa',          '谷歌验证码状态',     '查看 TOTP 绑定状态（不含密钥明文）',       true,  820),
    ('/api/v1/user-mfa',                  'POST',   'userMfa',          '谷歌验证码生成验证', '生成密钥、首次绑定验证与日常验证',        true,  821),
    ('/api/v1/user-mfa',                  'PUT',    'userMfa',          '谷歌验证码开关',     '开启或关闭谷歌验证码',                     true,  822),
    ('/api/v1/user-mfa',                  'DELETE', 'userMfa',          '谷歌验证码重置',     '清除密钥、恢复码与绑定状态',               true,  823),
    ('/api/v1/user-external-identities', 'GET',    'externalIdentity', '第三方账号查看',     '查看用户绑定的其它平台账号',               false, 830),
    ('/api/v1/user-external-identities', 'POST',   'externalIdentity', '第三方账号绑定',     '登记其它平台授权登录信息',                 true,  831),
    ('/api/v1/user-external-identities', 'PUT',    'externalIdentity', '第三方账号设置',     '修改外部账号资料与状态',                   true,  832),
    ('/api/v1/user-external-identities', 'DELETE', 'externalIdentity', '第三方账号解绑',     '撤销其它平台账号绑定',                     true,  833)
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/platform/modules', 'GET', 'platform', '平台模块查看', '查看已编译模块与运行时启用状态', false, 700)
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/user-security', 'GET',    'userSecurity', '安全凭据查看',
     '超级管理员查看任意用户密码是否已设、谷歌验证密钥明文与恢复码剩余数（恢复码仅存哈希不可回看）', true, 840),
    ('/api/v1/user-security', 'PUT',    'userSecurity', '安全凭据重置',
     '超级管理员重置任意用户密码或重新签发恢复码（明文仅响应一次）；并抬升 security_epoch', true, 841),
    ('/api/v1/user-security', 'DELETE', 'userSecurity', '安全凭据清除',
     '超级管理员清除任意用户谷歌验证密钥、恢复码与绑定状态', true, 842)
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/system/settings', 'GET',  'system', '系统设置查看', '查看租户普通系统配置', false, 700, 'system:config:read'),
    ('/api/v1/system/settings', 'PUT',  'system', '系统设置修改', '修改租户普通系统配置（不含密钥）', true, 710, 'system:config:write'),
    ('/api/v1/scheduler/jobs',  'GET',  'system', '定时任务查看', '查看定时任务定义与执行记录', false, 720, 'system:scheduler:list'),
    ('/api/v1/scheduler/jobs',  'POST', 'system', '定时任务变更', '创建、启停或触发定时任务', true, 730, 'system:scheduler:manage'),
    ('/api/v1/scheduler/jobs',  'PUT',  'system', '定时任务更新', '更新定时任务定义', true, 740, 'system:scheduler:update'),
    ('/api/v1/scheduler/jobs',  'DELETE', 'system', '定时任务删除', '删除定时任务定义（执行记录级联删除）', true, 745, 'system:scheduler:delete'),
    ('/api/v1/system/resource-schedule', 'GET', 'system', '资源调度查看', '查看实时资源负载、当前倾斜配额与调度日志', false, 715, 'system:resource:read'),
    ('/api/v1/open-api/endpoints', 'GET',  'platform', '开放 API 查看', '查看临时/开放 API 定义', false, 800, 'system:openapi:list'),
    ('/api/v1/open-api/endpoints', 'POST', 'platform', '开放 API 创建', '创建开放 API 定义', true, 810, 'system:openapi:create'),
    ('/api/v1/open-api/endpoints', 'PUT',  'platform', '开放 API 更新', '更新或启停开放 API', true, 820, 'system:openapi:update'),
    ('/api/v1/open-api/endpoints', 'DELETE', 'platform', '开放 API 删除', '删除开放 API 定义', true, 830, 'system:openapi:delete')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/user-lifecycle', 'GET', 'userLifecycle', '账户状态查看',
     '查看用户生命周期状态与变更记录', false, 850, 'system:user:lifecycle:read'),
    ('/api/v1/user-lifecycle/freeze', 'POST', 'userLifecycle', '冻结账户',
     '冻结用户账户并可设置冻结期限', true, 851, 'system:user:lifecycle:freeze'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST', 'userLifecycle', '解除冻结',
     '解除用户冻结状态', true, 852, 'system:user:lifecycle:unfreeze'),
    ('/api/v1/user-lifecycle/disable', 'POST', 'userLifecycle', '禁用账户',
     '禁用用户账户', true, 853, 'system:user:lifecycle:disable'),
    ('/api/v1/user-lifecycle/restore', 'POST', 'userLifecycle', '恢复账户',
     '恢复禁用或锁定账户（不含已注销）', true, 854, 'system:user:lifecycle:restore'),
    ('/api/v1/user-lifecycle/lock', 'POST', 'userLifecycle', '锁定账户',
     '管理员锁定用户账户', true, 855, 'system:user:lifecycle:lock'),
    ('/api/v1/user-lifecycle/close', 'POST', 'userLifecycle', '注销申请处理',
     '提交或取消账户注销流程', true, 856, 'system:user:lifecycle:close'),
    ('/api/v1/user-lifecycle/close-confirm', 'POST', 'userLifecycle', '确认注销',
     '确认完成账户注销（极高风险）', true, 857, 'system:user:lifecycle:close_confirm'),
    ('/api/v1/user-lifecycle/restore-closed', 'POST', 'userLifecycle', '恢复已注销账户',
     '受控恢复已注销账户（极高风险）', true, 858, 'system:user:lifecycle:restore_closed')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/users/login-locks', 'GET', 'users', '临时登录锁定查看',
     '查看因登录失败被暂时锁定的账户', false, 120, 'users:login-lock:read'),
    ('/api/v1/users/login-unlock', 'POST', 'users', '解除临时登录锁定',
     '超级管理员解除账户的临时登录锁定', true, 121, 'users:login-lock:unlock'),
    ('/api/v1/users/sessions', 'GET', 'users', '在线会话查看',
     '查看指定用户的在线状态与活跃会话', false, 122, 'users:session:read'),
    ('/api/v1/users/force-logout', 'POST', 'users', '强制用户下线',
     '超级管理员立即吊销目标用户全部登录会话', true, 123, 'users:session:force-logout'),
    ('/api/v1/users/delete-preview', 'GET', 'users', '删除影响预览',
     '预览彻底删除用户将清理的关联数据量', false, 124, 'users:delete:preview'),
    ('/api/v1/users/delete', 'DELETE', 'users', '彻底删除用户',
     '超级管理员物理删除用户及其全部关联业务数据（极高风险）', true, 125, 'users:delete')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/telegram/settings', 'GET', 'telegram', 'Telegram 通知查看',
     '查看 Telegram 通知开关、配置与投递记录', false, 860, 'telegram:settings:read'),
    ('/api/v1/telegram/settings', 'PUT', 'telegram', 'Telegram 通知修改',
     '修改 Telegram 通知总开关与热更新配置', true, 861, 'telegram:settings:write'),
    ('/api/v1/telegram/test', 'POST', 'telegram', 'Telegram 通知测试',
     '发送一条 Telegram 测试通知', true, 862, 'telegram:test:send')
ON CONFLICT (object, action) DO NOTHING;

-- ----------------------------------------------------------------------------
-- 3. 其它平台授权登录目录
-- ----------------------------------------------------------------------------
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
-- 4. Casbin 策略基线（14 个 INSERT 块，与迁移 0014/0017/0019/0023/0024/0025/0026/0027 块数对齐）
--    p：v0=角色, v1=租户, v2=对象, v3=动作
-- ----------------------------------------------------------------------------

-- [1/10] 超级管理员：核心业务模块（对应 0014 admin）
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

-- [2/10] 管理员：业务管理基线（对应历史 member 能力上移，不含授权矩阵写）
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
    ('/api/v1/events', 'GET')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

-- [3/10] 财务 / 营运 / 操作员：基础只读（对应 0019 平台角色）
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

-- [4/10] 超级管理员：设置类接口（对应 0017）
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

-- [5/10] 超级管理员：用户扩展 / MFA / 第三方账号（对应 0019 admin）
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

-- [6/10] 管理员：用户扩展 / MFA 操作（不含安全凭据明文查看）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'manager', t.id::text, v.obj, v.act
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
    ('/api/v1/user-external-identities', 'DELETE'),
    ('/api/v1/audit-logs', 'GET'),
    ('/api/v1/platform/modules', 'GET')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- [7/10] 超级管理员：平台模块（对应 0023）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/platform/modules', 'GET'
FROM tenants t
ON CONFLICT DO NOTHING;

-- 超级管理员查看并解除临时登录锁定。
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/users/login-locks', 'GET'),
    ('/api/v1/users/login-unlock', 'POST')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- [8/10] 超级管理员：安全凭据查看 / 重置 / 清除（对应 0024，仅 admin）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-security', 'GET'),
    ('/api/v1/user-security', 'PUT'),
    ('/api/v1/user-security', 'DELETE')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- [9/10] 代理 / 客户：下游最小权限（对应 0024）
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
      SELECT 1 FROM permission_catalog pc
      WHERE pc.object = v.obj AND pc.action = v.act
  )
ON CONFLICT DO NOTHING;

-- [10/11] 占位对齐块：通知已读等补充只读（保持与迁移 INSERT 块数一致）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', r.name, r.tenant_id::text, '/api/v1/notifications', 'POST'
FROM roles r
WHERE r.name IN ('finance', 'operations', 'operator')
  AND r.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM permission_catalog pc
      WHERE pc.object = '/api/v1/notifications' AND pc.action = 'POST'
  )
ON CONFLICT DO NOTHING;

-- [11/12] 0025 customer 角色业务只读补齐
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', r.name, r.tenant_id::text, v.obj, v.act
FROM roles r
CROSS JOIN (VALUES
    ('/api/v1/files', 'GET'),
    ('/api/v1/tasks', 'GET'),
    ('/api/v1/notifications', 'GET'),
    ('/api/v1/notifications', 'POST')
) AS v(obj, act)
WHERE r.name = 'customer'
  AND r.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM permission_catalog pc WHERE pc.object = v.obj AND pc.action = v.act
  )
ON CONFLICT DO NOTHING;

-- [12/14] V2.0 系统设置 / 定时任务 / 开放 API（0026）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/system/settings', 'GET'),
    ('/api/v1/system/settings', 'PUT'),
    ('/api/v1/scheduler/jobs', 'GET'),
    ('/api/v1/scheduler/jobs', 'POST'),
    ('/api/v1/scheduler/jobs', 'PUT'),
    ('/api/v1/open-api/endpoints', 'GET'),
    ('/api/v1/open-api/endpoints', 'POST'),
    ('/api/v1/open-api/endpoints', 'PUT'),
    ('/api/v1/open-api/endpoints', 'DELETE')
) AS v(obj, act)
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = v.obj AND c.v3 = v.act
)
ON CONFLICT DO NOTHING;

-- [13/16] 定时任务删除权限（0031）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/scheduler/jobs', 'DELETE'
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = '/api/v1/scheduler/jobs' AND c.v3 = 'DELETE'
)
ON CONFLICT DO NOTHING;

-- [15/17] 任务审批权限（0033）：已有任务操作权限的角色同步获得审批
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

-- [14/16] 资源调度查看权限（0032）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/system/resource-schedule', 'GET'
FROM tenants t
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = '/api/v1/system/resource-schedule' AND c.v3 = 'GET'
)
ON CONFLICT DO NOTHING;

-- [15/16] 用户生命周期：admin 全量（0027）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-lifecycle', 'GET'),
    ('/api/v1/user-lifecycle/freeze', 'POST'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST'),
    ('/api/v1/user-lifecycle/disable', 'POST'),
    ('/api/v1/user-lifecycle/restore', 'POST'),
    ('/api/v1/user-lifecycle/lock', 'POST'),
    ('/api/v1/user-lifecycle/close', 'POST'),
    ('/api/v1/user-lifecycle/close-confirm', 'POST'),
    ('/api/v1/user-lifecycle/restore-closed', 'POST')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

-- [15/15] 用户生命周期：manager 中风险操作（0027）
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'manager', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/user-lifecycle', 'GET'),
    ('/api/v1/user-lifecycle/freeze', 'POST'),
    ('/api/v1/user-lifecycle/unfreeze', 'POST'),
    ('/api/v1/user-lifecycle/lock', 'POST')
) AS v(obj, act)
WHERE EXISTS (
    SELECT 1 FROM permission_catalog pc
    WHERE pc.object = v.obj AND pc.action = v.act
)
ON CONFLICT DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/telegram/settings', 'GET'),
    ('/api/v1/telegram/settings', 'PUT'),
    ('/api/v1/telegram/test', 'POST')
) AS v(obj, act)
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = v.obj AND c.v3 = v.act
)
ON CONFLICT DO NOTHING;

-- 超级管理员在线会话查看、强制下线、彻底删除用户（对应 0037）。
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/users/sessions', 'GET'),
    ('/api/v1/users/force-logout', 'POST'),
    ('/api/v1/users/delete-preview', 'GET'),
    ('/api/v1/users/delete', 'DELETE')
) AS v(obj, act)
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = v.obj AND c.v3 = v.act
)
ON CONFLICT DO NOTHING;

-- ----------------------------------------------------------------------------
-- 5. 内置定时任务（0026 + 0028）
-- ----------------------------------------------------------------------------
INSERT INTO scheduler_jobs (job_key, name, cron_expr, handler_key, enabled, timeout_seconds, description, module_code)
VALUES
    ('system.idempotency.cleanup', '幂等键清理', '0 */1 * * *', 'system.idempotency.cleanup', true, 120,
     '清理过期幂等键', 'system.scheduler'),
    ('system.security.cleanup', '安全事件清理', '15 */6 * * *', 'system.security.cleanup', true, 120,
     '按保留期清理安全事件', 'system.scheduler'),
    ('system.userlife.unfreeze_expired', '冻结到期自动解冻', '*/5 * * * *', 'system.userlife.unfreeze_expired', true, 120,
     '扫描 status=frozen 且 status_until 已到期的账户并自动解冻', 'system.scheduler')
ON CONFLICT (job_key) DO NOTHING;

-- ----------------------------------------------------------------------------
-- 6. 平台模块目录（0023 + 0026）
-- ----------------------------------------------------------------------------
INSERT INTO platform_modules (code, name, description, latest_version, feature_key, is_core) VALUES
    ('user.core', '用户中心', '用户、登录会话与主体扩展', '1.0.0', '', TRUE),
    ('tenant.core', '租户中心', '多租户隔离基础', '1.0.0', '', TRUE),
    ('authz.core', '授权中心', 'RBAC / Casbin 操作权限', '1.0.0', '', TRUE),
    ('audit.core', '审计中心', '审计日志与安全事件', '1.0.0', '', TRUE),
    ('system.config', '系统设置', '租户普通系统配置', '1.0.0', '', TRUE),
    ('system.scheduler', '定时任务', '统一 Cron 调度与执行记录', '1.0.0', '', TRUE),
    ('system.openapi', '开放 API', '临时/可配置 API 接入', '1.0.0', '', FALSE),
    ('registration.core', '注册审批', '开放注册与审批', '1.0.0', 'registration', FALSE),
    ('file.center', '文件中心', '文件上传下载与元数据', '1.0.0', 'files', FALSE),
    ('file.chunked', '分片上传', '大文件分片与断点续传', '1.0.0', 'chunkedUpload', FALSE),
    ('task.center', '任务中心', '任务派发与回执', '1.0.0', 'tasks', FALSE),
    ('event.center', '事件中心', 'Outbox 事件', '1.0.0', 'events', FALSE),
    ('webhook.center', 'Webhook', '外部回调接入', '1.0.0', 'webhooks', FALSE),
    ('notify.center', '通知中心', '站内通知', '1.0.0', 'notifications', FALSE),
    ('notify.telegram', 'Telegram 通知', '将后台操作推送到 Telegram，配置可热更新', '1.0.0', '', FALSE)
ON CONFLICT (code) DO NOTHING;

INSERT INTO platform_module_dependencies (module_code, depends_on_code) VALUES
    ('authz.core', 'user.core'),
    ('authz.core', 'tenant.core'),
    ('audit.core', 'user.core'),
    ('registration.core', 'user.core'),
    ('file.center', 'user.core'),
    ('file.chunked', 'file.center'),
    ('task.center', 'user.core'),
    ('event.center', 'user.core'),
    ('webhook.center', 'event.center'),
    ('notify.center', 'event.center'),
    ('notify.telegram', 'user.core')
ON CONFLICT DO NOTHING;

COMMIT;
