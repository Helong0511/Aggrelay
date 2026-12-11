-- ============================================================================
-- 0034 Telegram 操作通知模块：配置、规则与投递记录。
-- 总开关默认开启；配置保存在表中，运行时按 revision 热更新，无需重启。
-- ============================================================================

BEGIN;

CREATE TABLE IF NOT EXISTS telegram_settings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    bot_token_enc BYTEA,
    chat_id TEXT NOT NULL DEFAULT '',
    api_base TEXT NOT NULL DEFAULT 'https://api.telegram.org',
    parse_mode TEXT NOT NULL DEFAULT '',
    message_thread_id TEXT NOT NULL DEFAULT '',
    notify_login BOOLEAN NOT NULL DEFAULT true,
    notify_user BOOLEAN NOT NULL DEFAULT true,
    notify_authz BOOLEAN NOT NULL DEFAULT true,
    notify_lifecycle BOOLEAN NOT NULL DEFAULT true,
    notify_task BOOLEAN NOT NULL DEFAULT true,
    notify_file BOOLEAN NOT NULL DEFAULT true,
    notify_security BOOLEAN NOT NULL DEFAULT true,
    notify_other BOOLEAN NOT NULL DEFAULT true,
    include_success BOOLEAN NOT NULL DEFAULT true,
    include_failure BOOLEAN NOT NULL DEFAULT true,
    revision BIGINT NOT NULL DEFAULT 1,
    updated_by UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_settings_tenant_uniq UNIQUE (tenant_id),
    CONSTRAINT telegram_settings_chat_len CHECK (octet_length(chat_id) <= 64),
    CONSTRAINT telegram_settings_api_len CHECK (octet_length(api_base) BETWEEN 8 AND 256),
    CONSTRAINT telegram_settings_parse_check CHECK (parse_mode IN ('', 'HTML', 'Markdown', 'MarkdownV2')),
    CONSTRAINT telegram_settings_thread_len CHECK (octet_length(message_thread_id) <= 32),
    CONSTRAINT telegram_settings_revision_check CHECK (revision >= 1)
);

CREATE TABLE IF NOT EXISTS telegram_notify_rules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    event_key TEXT NOT NULL,
    label TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_notify_rules_event_len CHECK (octet_length(event_key) BETWEEN 1 AND 128),
    CONSTRAINT telegram_notify_rules_label_len CHECK (octet_length(label) <= 128),
    CONSTRAINT telegram_notify_rules_uniq UNIQUE (tenant_id, event_key)
);

CREATE TABLE IF NOT EXISTS telegram_delivery_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    event_key TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'success',
    detail TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT telegram_delivery_logs_status_check CHECK (status IN ('success', 'failed', 'skipped')),
    CONSTRAINT telegram_delivery_logs_event_len CHECK (octet_length(event_key) <= 128),
    CONSTRAINT telegram_delivery_logs_detail_len CHECK (octet_length(detail) <= 500)
);

CREATE INDEX IF NOT EXISTS telegram_notify_rules_tenant_idx
    ON telegram_notify_rules (tenant_id, event_key);

CREATE INDEX IF NOT EXISTS telegram_delivery_logs_tenant_created_idx
    ON telegram_delivery_logs (tenant_id, created_at DESC);

DROP TRIGGER IF EXISTS trg_telegram_settings_updated_at ON telegram_settings;
CREATE TRIGGER trg_telegram_settings_updated_at
    BEFORE UPDATE ON telegram_settings
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

DROP TRIGGER IF EXISTS trg_telegram_notify_rules_updated_at ON telegram_notify_rules;
CREATE TRIGGER trg_telegram_notify_rules_updated_at
    BEFORE UPDATE ON telegram_notify_rules
    FOR EACH ROW EXECUTE FUNCTION aggrelay_set_updated_at();

INSERT INTO platform_modules (code, name, description, latest_version, feature_key, is_core)
VALUES ('notify.telegram', 'Telegram 通知', '将后台操作推送到 Telegram，配置可热更新', '1.0.0', '', FALSE)
ON CONFLICT (code) DO NOTHING;

INSERT INTO platform_module_dependencies (module_code, depends_on_code)
VALUES ('notify.telegram', 'user.core')
ON CONFLICT DO NOTHING;

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/telegram/settings', 'GET', 'telegram', 'Telegram 通知查看',
     '查看 Telegram 通知开关、配置与投递记录', false, 860, 'telegram:settings:read'),
    ('/api/v1/telegram/settings', 'PUT', 'telegram', 'Telegram 通知修改',
     '修改 Telegram 通知总开关与热更新配置', true, 861, 'telegram:settings:write'),
    ('/api/v1/telegram/test', 'POST', 'telegram', 'Telegram 通知测试',
     '发送一条 Telegram 测试通知', true, 862, 'telegram:test:send')
ON CONFLICT (object, action) DO NOTHING;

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

COMMIT;
