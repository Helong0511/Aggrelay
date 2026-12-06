-- 阶段 8：用户 / 角色 / 功能全可配置 + 数据库结构治理。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。
--
-- 设计边界（务必遵守，G15 门禁会校验）：
--   1. 本迁移是纯 additive：只新增表、列、约束、索引、触发器函数与只读视图，
--      不修改或删除任何已应用迁移，不改写既有业务数据语义，可重复执行。
--   2. 角色「绑定关系」与「权限策略」的唯一权威仍是 casbin_rule（g / p 规则），
--      本迁移只补角色与功能点的「元数据」，不建立第二套授权事实源，避免双写漂移。
--   3. permission_catalog.enabled 只控制权限矩阵中的展示与可配置性，
--      不是授权开关；服务端 permitted() 始终强制，前端隐藏不能替代授权。
--   4. users / roles 的租户隔离由 tenant_id 与查询条件强制，视图不暴露 password_hash。
--   5. 所有 updated_at 由数据库触发器统一维护，避免各应用层 UPDATE 语句漏写导致时间漂移。

BEGIN;

-- ============================================================================
-- 1. 统一 updated_at 触发器函数（此前全库 0 个触发器）
-- ============================================================================
CREATE OR REPLACE FUNCTION aggrelay_set_updated_at()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;

-- 触发器统一在文件末尾挂载：此时 roles / permission_catalog 已建好，
-- casbin_rule.updated_at 也已补齐，避免前半段 DO 块跳过尚不存在的表。

-- ============================================================================
-- 2. 角色实体：内置角色 + 租户自定义角色的元数据
-- ============================================================================
CREATE TABLE IF NOT EXISTS roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    -- 与 casbin_rule.v0 / g 规则中的角色名严格一致，小写 ASCII。
    name TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    -- 内置角色禁止改名与删除；自定义角色可完整编辑。
    is_system BOOLEAN NOT NULL DEFAULT false,
    -- 注册审批未指定角色时使用的默认角色；同租户内至多一个。
    is_default BOOLEAN NOT NULL DEFAULT false,
    sort_order INTEGER NOT NULL DEFAULT 100,
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ,
    CONSTRAINT roles_name_check
        CHECK (name ~ '^[a-z0-9._-]{1,64}$'),
    CONSTRAINT roles_display_name_check CHECK (octet_length(display_name) <= 128),
    CONSTRAINT roles_description_check CHECK (octet_length(description) <= 500),
    CONSTRAINT roles_sort_order_check CHECK (sort_order BETWEEN 0 AND 100000)
);

CREATE UNIQUE INDEX IF NOT EXISTS roles_tenant_name_uniq
    ON roles (tenant_id, name)
    WHERE deleted_at IS NULL;

-- 同租户只允许一个启用的默认角色。
CREATE UNIQUE INDEX IF NOT EXISTS roles_tenant_default_uniq
    ON roles (tenant_id)
    WHERE is_default AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS roles_tenant_order_idx
    ON roles (tenant_id, sort_order, name)
    WHERE deleted_at IS NULL;

-- 回填内置角色：以 tenants 为租户权威，三个内置角色逐租户补齐。
-- 注册审批的默认角色是 member，与 internal/api/registration.go 的缺省值一致。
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

-- ============================================================================
-- 3. 功能点清单：与 internal/app/app.go 的 permitted(object, action) 一一对应
--    标签 / 描述 / 分组 / 是否敏感 / 排序 / 是否展示均可由管理员修改。
-- ============================================================================
CREATE TABLE IF NOT EXISTS permission_catalog (
    id BIGSERIAL PRIMARY KEY,
    object TEXT NOT NULL,
    action TEXT NOT NULL,
    module TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    is_sensitive BOOLEAN NOT NULL DEFAULT false,
    enabled BOOLEAN NOT NULL DEFAULT true,
    sort_order INTEGER NOT NULL DEFAULT 100,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT permission_catalog_object_check
        CHECK (object ~ '^/[a-zA-Z0-9/_.:*-]{1,255}$'),
    CONSTRAINT permission_catalog_action_check
        CHECK (action IN ('GET', 'POST', 'PUT', 'DELETE', 'PATCH')),
    CONSTRAINT permission_catalog_module_check CHECK (octet_length(module) <= 64),
    CONSTRAINT permission_catalog_label_check CHECK (octet_length(label) <= 128),
    CONSTRAINT permission_catalog_description_check CHECK (octet_length(description) <= 500),
    CONSTRAINT permission_catalog_sort_check CHECK (sort_order BETWEEN 0 AND 100000),
    CONSTRAINT permission_catalog_unique UNIQUE (object, action)
);

CREATE INDEX IF NOT EXISTS permission_catalog_module_order_idx
    ON permission_catalog (module, sort_order, object, action);

-- 从真实路由表回填功能点（新增路由必须同步迁移与前端清单，G15 双向比对）。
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

-- ============================================================================
-- 4. users 详细设置字段（原表仅 8 列，无法记录任何可修改的资料）
-- ============================================================================
ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS phone TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS locale TEXT NOT NULL DEFAULT 'zh-CN';
ALTER TABLE users ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT 'UTC';
ALTER TABLE users ADD COLUMN IF NOT EXISTS notes TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ;
ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN IF NOT EXISTS failed_login_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_display_name_check;
ALTER TABLE users ADD CONSTRAINT users_display_name_check CHECK (octet_length(display_name) <= 128);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_check;
ALTER TABLE users ADD CONSTRAINT users_email_check
    CHECK (octet_length(email) <= 254 AND email !~ '[\r\n]');
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_phone_check;
ALTER TABLE users ADD CONSTRAINT users_phone_check CHECK (octet_length(phone) <= 32);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_locale_check;
ALTER TABLE users ADD CONSTRAINT users_locale_check
    CHECK (locale ~ '^[A-Za-z0-9_-]{1,35}$');
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_timezone_check;
ALTER TABLE users ADD CONSTRAINT users_timezone_check
    CHECK (timezone ~ '^[A-Za-z0-9_/+.:-]{1,64}$');
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_notes_check;
ALTER TABLE users ADD CONSTRAINT users_notes_check CHECK (octet_length(notes) <= 2000);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_failed_login_check;
ALTER TABLE users ADD CONSTRAINT users_failed_login_check CHECK (failed_login_attempts >= 0);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_username_check;
-- NOT VALID：只约束新写入，不追溯校验历史行，避免迁移被历史数据阻断。
ALTER TABLE users ADD CONSTRAINT users_username_check
    CHECK (username ~ '^[a-z0-9._-]{3,128}$') NOT VALID;

-- 服务端状态筛选 + 键集分页复合索引（原 users_tenant_status_idx 只含 status）。
CREATE INDEX IF NOT EXISTS users_tenant_status_created_idx
    ON users (tenant_id, status, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

-- 邮箱检索（仅索引非空邮箱，避免全空值时索引膨胀）。
CREATE INDEX IF NOT EXISTS users_tenant_email_idx
    ON users (tenant_id, lower(email))
    WHERE deleted_at IS NULL AND email <> '';

-- ============================================================================
-- 5. audit_logs 设置变更追溯字段与查询索引
-- ============================================================================
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS actor_username TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS target_type TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS target_id TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS before_data JSONB;
ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS after_data JSONB;

ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_target_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_target_check
    CHECK (octet_length(target_type) <= 64 AND octet_length(target_id) <= 128);
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_actor_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_check CHECK (octet_length(actor_username) <= 128);
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_before_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_before_check
    CHECK (octet_length(before_data::text) <= 65536);
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_after_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_after_check
    CHECK (octet_length(after_data::text) <= 65536);

CREATE INDEX IF NOT EXISTS audit_logs_tenant_target_time_idx
    ON audit_logs (tenant_id, target_type, target_id, created_at DESC)
    WHERE target_id <> '';
CREATE INDEX IF NOT EXISTS audit_logs_tenant_action_time_idx
    ON audit_logs (tenant_id, action, created_at DESC);
CREATE INDEX IF NOT EXISTS audit_logs_tenant_actor_time_idx
    ON audit_logs (tenant_id, actor_username, created_at DESC)
    WHERE actor_username <> '';

-- ============================================================================
-- 6. casbin_rule 结构约束与按租户查询索引
-- ============================================================================
ALTER TABLE casbin_rule ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_ptype_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_ptype_check
    CHECK (ptype IN ('p', 'g')) NOT VALID;
-- 列序约定（务必与 internal/authz/adapter.go 保持一致）：
--   p 规则：v0=角色, v1=租户, v2=对象, v3=动作
--   g 规则：v0=用户, v1=角色, v2=租户
-- 因此「租户列」在 p 中是 v1、在 g 中是 v2，不能统一按 v1 校验。
ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_domain_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_domain_check
    CHECK (
        (ptype = 'p' AND (v1 = '' OR v1 ~ '^[0-9a-fA-F-]{1,64}$'))
        OR (ptype = 'g' AND (v2 = '' OR v2 ~ '^[0-9a-fA-F-]{1,64}$'))
    ) NOT VALID;
ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_subject_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_subject_check
    CHECK (v0 = '' OR v0 ~ '^[a-zA-Z0-9._:-]{1,128}$') NOT VALID;

-- p 规则按「租户(v1) + 主体角色(v0)」查策略。
CREATE INDEX IF NOT EXISTS casbin_rule_p_tenant_subject_idx
    ON casbin_rule (v1, ptype, v0)
    WHERE ptype = 'p';
-- g 规则按「租户(v2) + 用户(v0)」查角色绑定。
CREATE INDEX IF NOT EXISTS casbin_rule_g_tenant_user_idx
    ON casbin_rule (v2, ptype, v0)
    WHERE ptype = 'g';

-- ============================================================================
-- 7. 只读视图：把「各个设置」以可查询的结构体现出来
--    所有视图都不含 password_hash、令牌或请求体。
-- ============================================================================
CREATE OR REPLACE VIEW v_user_settings AS
SELECT
    u.id::text                    AS user_id,
    u.tenant_id::text             AS tenant_id,
    u.username,
    u.display_name,
    u.email,
    u.phone,
    u.locale,
    u.timezone,
    u.notes,
    u.status,
    u.must_change_password,
    u.failed_login_attempts,
    u.locked_until,
    u.last_login_at,
    u.password_changed_at,
    u.created_at,
    u.updated_at,
    -- 以 JSON 文本输出，避免 database/sql 扫描 PostgreSQL text[] 的字面量格式差异。
    COALESCE(array_to_json(role_agg.roles)::text, '[]') AS roles,
    COALESCE(role_agg.role_count, 0)                    AS role_count
FROM users u
LEFT JOIN LATERAL (
    SELECT array_agg(c.v1 ORDER BY c.v1) AS roles, count(*) AS role_count
    FROM casbin_rule c
    WHERE c.ptype = 'g' AND c.v2 = u.tenant_id::text AND c.v0 = u.id::text
) role_agg ON true
WHERE u.deleted_at IS NULL;

CREATE OR REPLACE VIEW v_roles_catalog AS
SELECT
    r.id::text        AS role_id,
    r.tenant_id::text AS tenant_id,
    r.name,
    r.display_name,
    r.description,
    r.is_system,
    r.is_default,
    r.enabled,
    r.sort_order,
    r.created_at,
    r.updated_at,
    COALESCE(p.policy_count, 0) AS permission_count,
    COALESCE(b.binding_count, 0) AS user_count
FROM roles r
LEFT JOIN LATERAL (
    SELECT count(*) AS policy_count FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v1 = r.tenant_id::text AND c.v0 = r.name
) p ON true
LEFT JOIN LATERAL (
    SELECT count(DISTINCT c.v0) AS binding_count FROM casbin_rule c
    WHERE c.ptype = 'g' AND c.v2 = r.tenant_id::text AND c.v1 = r.name
) b ON true
WHERE r.deleted_at IS NULL;

CREATE OR REPLACE VIEW v_permission_catalog AS
SELECT
    pc.id,
    pc.object,
    pc.action,
    pc.module,
    pc.label,
    pc.description,
    pc.is_sensitive,
    pc.enabled,
    pc.sort_order,
    pc.created_at,
    pc.updated_at,
    EXISTS (
        SELECT 1 FROM casbin_rule c
        WHERE c.ptype = 'p' AND c.v2 = pc.object AND c.v3 = pc.action
    ) AS in_use
FROM permission_catalog pc;

-- ============================================================================
-- 8. 挂载统一 updated_at 触发器（全部表此刻均已就绪）
--    原先全库 0 个触发器，updated_at 完全依赖各应用层 UPDATE 手写，容易漂移。
-- ============================================================================
DO $$
DECLARE
    target TEXT;
BEGIN
    FOREACH target IN ARRAY ARRAY[
        'users', 'tenants', 'registration_requests', 'tasks',
        'upload_sessions', 'roles', 'permission_catalog', 'casbin_rule'
    ] LOOP
        IF to_regclass('public.' || target) IS NOT NULL THEN
            EXECUTE format(
                'DROP TRIGGER IF EXISTS %I ON public.%I',
                'trg_' || target || '_updated_at', target
            );
            EXECUTE format(
                'CREATE TRIGGER %I BEFORE UPDATE ON public.%I '
                || 'FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at()',
                'trg_' || target || '_updated_at', target
            );
        END IF;
    END LOOP;
END;
$$;

COMMIT;
