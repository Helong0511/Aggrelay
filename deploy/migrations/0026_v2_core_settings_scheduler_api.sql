-- ============================================================================
-- 0026 V2.0 核心补齐：系统设置、定时任务、语义权限码、临时 API 定义
--
-- 约定：
--   1. 敏感配置（JWT/DB 密码等）仍走环境变量，不入 system_settings 明文。
--   2. scheduler_jobs.handler_key 必须对应进程内白名单 Handler，禁止存 Shell。
--   3. api_endpoints.handler_key 同上；固定入口 /api/v1/open/:endpoint_key。
--   4. permission_catalog.code 为可选语义码，授权事实源仍是 casbin_rule（path+method）。
-- ============================================================================

BEGIN;

-- ----------------------------------------------------------------------------
-- 1. 系统设置（租户级普通配置）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS system_settings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    setting_key TEXT NOT NULL,
    setting_value TEXT NOT NULL DEFAULT '',
    value_type TEXT NOT NULL DEFAULT 'string',
    description TEXT NOT NULL DEFAULT '',
    is_public BOOLEAN NOT NULL DEFAULT false,
    updated_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT system_settings_key_check CHECK (setting_key ~ '^[a-z][a-z0-9_.]{1,63}$'),
    CONSTRAINT system_settings_type_check CHECK (value_type IN ('string', 'number', 'boolean', 'json')),
    CONSTRAINT system_settings_value_len CHECK (octet_length(setting_value) <= 8192),
    CONSTRAINT system_settings_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT system_settings_tenant_key_uniq UNIQUE (tenant_id, setting_key)
);

CREATE INDEX IF NOT EXISTS system_settings_tenant_idx
    ON system_settings (tenant_id, setting_key);

DROP TRIGGER IF EXISTS trg_system_settings_updated_at ON system_settings;
CREATE TRIGGER trg_system_settings_updated_at
    BEFORE UPDATE ON system_settings
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

-- ----------------------------------------------------------------------------
-- 2. 定时任务定义与执行记录
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS scheduler_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID,
    module_code TEXT NOT NULL DEFAULT 'system.scheduler',
    job_key TEXT NOT NULL,
    name TEXT NOT NULL,
    cron_expr TEXT NOT NULL,
    handler_key TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    timeout_seconds INTEGER NOT NULL DEFAULT 60,
    max_retries INTEGER NOT NULL DEFAULT 0,
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT scheduler_jobs_key_check CHECK (job_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT scheduler_jobs_handler_check CHECK (handler_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT scheduler_jobs_name_len CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT scheduler_jobs_cron_len CHECK (octet_length(cron_expr) BETWEEN 1 AND 128),
    CONSTRAINT scheduler_jobs_timeout_check CHECK (timeout_seconds BETWEEN 1 AND 86400),
    CONSTRAINT scheduler_jobs_retries_check CHECK (max_retries BETWEEN 0 AND 20),
    CONSTRAINT scheduler_jobs_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT scheduler_jobs_key_uniq UNIQUE (job_key)
);

CREATE INDEX IF NOT EXISTS scheduler_jobs_enabled_idx
    ON scheduler_jobs (enabled, job_key);

DROP TRIGGER IF EXISTS trg_scheduler_jobs_updated_at ON scheduler_jobs;
CREATE TRIGGER trg_scheduler_jobs_updated_at
    BEFORE UPDATE ON scheduler_jobs
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

CREATE TABLE IF NOT EXISTS scheduler_job_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id UUID NOT NULL REFERENCES scheduler_jobs(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'running',
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    attempt INTEGER NOT NULL DEFAULT 1,
    node_id TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    CONSTRAINT scheduler_job_runs_status_check
        CHECK (status IN ('running', 'success', 'failed', 'timeout', 'canceled')),
    CONSTRAINT scheduler_job_runs_attempt_check CHECK (attempt BETWEEN 1 AND 100),
    CONSTRAINT scheduler_job_runs_error_len CHECK (octet_length(error_message) <= 4000)
);

CREATE INDEX IF NOT EXISTS scheduler_job_runs_job_started_idx
    ON scheduler_job_runs (job_id, started_at DESC);

-- ----------------------------------------------------------------------------
-- 3. 临时 / 开放 API 定义（固定路由 + HandlerKey 白名单）
-- ----------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS api_endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_key TEXT NOT NULL,
    name TEXT NOT NULL,
    method TEXT NOT NULL DEFAULT 'POST',
    auth_type TEXT NOT NULL DEFAULT 'api_key',
    handler_key TEXT NOT NULL,
    rate_limit_per_minute INTEGER NOT NULL DEFAULT 60,
    enabled BOOLEAN NOT NULL DEFAULT false,
    expires_at TIMESTAMPTZ,
    ip_allowlist TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT api_endpoints_key_check CHECK (endpoint_key ~ '^[a-z][a-z0-9_-]{1,63}$'),
    CONSTRAINT api_endpoints_method_check CHECK (method IN ('GET', 'POST', 'PUT', 'DELETE')),
    CONSTRAINT api_endpoints_auth_check CHECK (auth_type IN ('api_key', 'hmac', 'none')),
    CONSTRAINT api_endpoints_handler_check CHECK (handler_key ~ '^[a-z][a-z0-9_.-]{1,63}$'),
    CONSTRAINT api_endpoints_name_len CHECK (octet_length(name) BETWEEN 1 AND 128),
    CONSTRAINT api_endpoints_rate_check CHECK (rate_limit_per_minute BETWEEN 1 AND 100000),
    CONSTRAINT api_endpoints_desc_len CHECK (octet_length(description) <= 500),
    CONSTRAINT api_endpoints_tenant_key_uniq UNIQUE (tenant_id, endpoint_key)
);

CREATE INDEX IF NOT EXISTS api_endpoints_tenant_enabled_idx
    ON api_endpoints (tenant_id, enabled, endpoint_key);

DROP TRIGGER IF EXISTS trg_api_endpoints_updated_at ON api_endpoints;
CREATE TRIGGER trg_api_endpoints_updated_at
    BEFORE UPDATE ON api_endpoints
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

CREATE TABLE IF NOT EXISTS api_endpoint_keys (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_id UUID NOT NULL REFERENCES api_endpoints(id) ON DELETE CASCADE,
    key_id TEXT NOT NULL,
    secret_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    CONSTRAINT api_endpoint_keys_key_id_check CHECK (octet_length(key_id) BETWEEN 8 AND 64),
    CONSTRAINT api_endpoint_keys_status_check CHECK (status IN ('active', 'revoked')),
    CONSTRAINT api_endpoint_keys_uniq UNIQUE (key_id)
);

CREATE TABLE IF NOT EXISTS api_endpoint_request_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    endpoint_id UUID NOT NULL,
    request_id TEXT NOT NULL DEFAULT '',
    client_ip INET,
    status_code INTEGER NOT NULL DEFAULT 0,
    result TEXT NOT NULL DEFAULT 'accepted',
    reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT api_endpoint_logs_result_check
        CHECK (result IN ('accepted', 'rejected', 'error')),
    CONSTRAINT api_endpoint_logs_reason_len CHECK (octet_length(reason) <= 500)
);

CREATE INDEX IF NOT EXISTS api_endpoint_request_logs_endpoint_time_idx
    ON api_endpoint_request_logs (endpoint_id, created_at DESC);

-- ----------------------------------------------------------------------------
-- 4. 语义权限码列（双轨兼容：code 可选，object+action 仍是鉴权键）
-- ----------------------------------------------------------------------------
ALTER TABLE permission_catalog
    ADD COLUMN IF NOT EXISTS code TEXT NOT NULL DEFAULT '';

-- 语义码格式由应用层校验；全新基线在 sql/02 内联 permission_catalog_code_check。
CREATE UNIQUE INDEX IF NOT EXISTS permission_catalog_code_uniq
    ON permission_catalog (code) WHERE code <> '';

-- ----------------------------------------------------------------------------
-- 5. 功能点与 admin 策略：系统设置 / 定时任务 / 开放 API
-- ----------------------------------------------------------------------------
INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/system/settings', 'GET',  'system', '系统设置查看', '查看租户普通系统配置', false, 700, 'system:config:read'),
    ('/api/v1/system/settings', 'PUT',  'system', '系统设置修改', '修改租户普通系统配置（不含密钥）', true, 710, 'system:config:write'),
    ('/api/v1/scheduler/jobs',  'GET',  'system', '定时任务查看', '查看定时任务定义与执行记录', false, 720, 'system:scheduler:list'),
    ('/api/v1/scheduler/jobs',  'POST', 'system', '定时任务变更', '创建、启停或触发定时任务', true, 730, 'system:scheduler:manage'),
    ('/api/v1/scheduler/jobs',  'PUT',  'system', '定时任务更新', '更新定时任务定义', true, 740, 'system:scheduler:update'),
    ('/api/v1/open-api/endpoints', 'GET',  'platform', '开放 API 查看', '查看临时/开放 API 定义', false, 800, 'system:openapi:list'),
    ('/api/v1/open-api/endpoints', 'POST', 'platform', '开放 API 创建', '创建开放 API 定义', true, 810, 'system:openapi:create'),
    ('/api/v1/open-api/endpoints', 'PUT',  'platform', '开放 API 更新', '更新或启停开放 API', true, 820, 'system:openapi:update'),
    ('/api/v1/open-api/endpoints', 'DELETE', 'platform', '开放 API 删除', '删除开放 API 定义', true, 830, 'system:openapi:delete')
ON CONFLICT (object, action) DO UPDATE
SET label = EXCLUDED.label,
    description = EXCLUDED.description,
    module = EXCLUDED.module,
    is_sensitive = EXCLUDED.is_sensitive,
    sort_order = EXCLUDED.sort_order,
    code = CASE WHEN permission_catalog.code = '' THEN EXCLUDED.code ELSE permission_catalog.code END,
    updated_at = now();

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

-- 内置清理任务登记（handler 由应用白名单实现；默认启用）
INSERT INTO scheduler_jobs (job_key, name, cron_expr, handler_key, enabled, timeout_seconds, description, module_code)
VALUES
    ('system.idempotency.cleanup', '幂等键清理', '0 */1 * * *', 'system.idempotency.cleanup', true, 120,
     '清理过期幂等键', 'system.scheduler'),
    ('system.security.cleanup', '安全事件清理', '15 */6 * * *', 'system.security.cleanup', true, 120,
     '按保留期清理安全事件', 'system.scheduler')
ON CONFLICT (job_key) DO NOTHING;

-- 默认系统设置键（每个租户）
INSERT INTO system_settings (tenant_id, setting_key, setting_value, value_type, description, is_public)
SELECT t.id, v.setting_key, v.setting_value, v.value_type, v.description, v.is_public
FROM tenants t
CROSS JOIN (VALUES
    ('system.name', 'Aggrelay', 'string', '系统显示名称', true),
    ('system.logo_url', '', 'string', 'Logo URL（可空）', true),
    ('system.default_page_size', '20', 'number', '列表默认分页大小', true),
    ('system.display_timezone', 'Asia/Shanghai', 'string', '界面展示时区（IANA）', true)
) AS v(setting_key, setting_value, value_type, description, is_public)
WHERE NOT EXISTS (
    SELECT 1 FROM system_settings s
    WHERE s.tenant_id = t.id AND s.setting_key = v.setting_key
);

-- 平台模块目录补齐
INSERT INTO platform_modules (code, name, description, latest_version, feature_key, is_core)
VALUES
    ('system.config', '系统设置', '租户普通系统配置', '1.0.0', '', true),
    ('system.scheduler', '定时任务', '统一 Cron 调度与执行记录', '1.0.0', '', true),
    ('system.openapi', '开放 API', '临时/可配置 API 接入', '1.0.0', '', false)
ON CONFLICT (code) DO NOTHING;

UPDATE casbin_policy_version SET version = version + 1, updated_at = now() WHERE id = 1;

COMMIT;
