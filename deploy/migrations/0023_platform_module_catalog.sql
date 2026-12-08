-- 0023_platform_module_catalog.sql
-- 平台化：模块目录与生产版本清单表（与 Features 双轨；本迁移只建结构与种子元数据）。
-- 不删除、不改写既有业务表；授权强制校验在后续 Sprint 接入。

BEGIN;

CREATE TABLE IF NOT EXISTS platform_modules (
    code            TEXT        PRIMARY KEY,
    name            TEXT        NOT NULL,
    description     TEXT        NOT NULL DEFAULT '',
    latest_version  TEXT        NOT NULL,
    feature_key     TEXT        NOT NULL DEFAULT '',
    is_core         BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT platform_modules_code_check CHECK (code ~ '^[a-z][a-z0-9_.]{1,63}$'),
    CONSTRAINT platform_modules_name_check CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT platform_modules_version_check CHECK (octet_length(latest_version) BETWEEN 1 AND 32),
    CONSTRAINT platform_modules_feature_key_check CHECK (octet_length(feature_key) <= 64)
);

CREATE TABLE IF NOT EXISTS platform_module_dependencies (
    module_code      TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE CASCADE,
    depends_on_code  TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE RESTRICT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (module_code, depends_on_code),
    CONSTRAINT platform_module_dependencies_no_self CHECK (module_code <> depends_on_code)
);

CREATE TABLE IF NOT EXISTS platform_releases (
    code            TEXT        PRIMARY KEY,
    name            TEXT        NOT NULL,
    core_version    TEXT        NOT NULL DEFAULT '',
    status          TEXT        NOT NULL DEFAULT 'draft',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at    TIMESTAMPTZ,
    created_by      UUID,
    CONSTRAINT platform_releases_name_check CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT platform_releases_status_check CHECK (status IN ('draft', 'published', 'retired'))
);

CREATE TABLE IF NOT EXISTS platform_release_items (
    release_code    TEXT        NOT NULL REFERENCES platform_releases(code) ON DELETE CASCADE,
    module_code     TEXT        NOT NULL REFERENCES platform_modules(code) ON DELETE RESTRICT,
    module_version  TEXT        NOT NULL,
    PRIMARY KEY (release_code, module_code),
    CONSTRAINT platform_release_items_version_check CHECK (octet_length(module_version) BETWEEN 1 AND 32)
);

CREATE INDEX IF NOT EXISTS platform_modules_feature_key_idx
    ON platform_modules (feature_key);

CREATE INDEX IF NOT EXISTS platform_release_items_module_idx
    ON platform_release_items (module_code, release_code);

INSERT INTO platform_modules (code, name, description, latest_version, feature_key, is_core) VALUES
    ('user.core', '用户中心', '用户、登录会话与主体扩展', '1.0.0', '', TRUE),
    ('tenant.core', '租户中心', '多租户隔离基础', '1.0.0', '', TRUE),
    ('authz.core', '授权中心', 'RBAC / Casbin 操作权限', '1.0.0', '', TRUE),
    ('audit.core', '审计中心', '审计日志与安全事件', '1.0.0', '', TRUE),
    ('registration.core', '注册审批', '开放注册与审批', '1.0.0', 'registration', FALSE),
    ('file.center', '文件中心', '文件上传下载与元数据', '1.0.0', 'files', FALSE),
    ('file.chunked', '分片上传', '大文件分片与断点续传', '1.0.0', 'chunkedUpload', FALSE),
    ('task.center', '任务中心', '任务派发与回执', '1.0.0', 'tasks', FALSE),
    ('event.center', '事件中心', 'Outbox 事件', '1.0.0', 'events', FALSE),
    ('webhook.center', 'Webhook', '外部回调接入', '1.0.0', 'webhooks', FALSE),
    ('notify.center', '通知中心', '站内通知', '1.0.0', 'notifications', FALSE)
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
    ('notify.center', 'event.center')
ON CONFLICT DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order)
VALUES
    ('/api/v1/platform/modules', 'GET', 'platform', '平台模块查看', '查看已编译模块与运行时启用状态', false, 700)
ON CONFLICT (object, action) DO NOTHING;

-- 为内置 admin 角色补齐平台模块只读策略（按租户 domain）。
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, '/api/v1/platform/modules', 'GET'
FROM tenants t
ON CONFLICT DO NOTHING;

-- 复用 0016 的 updated_at 维护函数（升级路径）；全量基线在 05_create_functions_triggers.sql 挂载。
DO $$
DECLARE
    target TEXT;
BEGIN
    IF to_regprocedure('public.aggrelay_set_updated_at()') IS NULL THEN
        RAISE EXCEPTION '缺少 aggrelay_set_updated_at()，请先应用 0016_admin_configurable';
    END IF;
    FOREACH target IN ARRAY ARRAY[
        'platform_modules'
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
