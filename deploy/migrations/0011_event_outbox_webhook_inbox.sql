-- 阶段 6：可靠事件中心的 Outbox / Inbox 与 Webhook 入站去重。
-- 业务变更与待投递事件必须写入同一事务；消费方按 (consumer_name, event_id) 唯一去重；
-- 外部回调按 (tenant_id, provider, external_event_id) 唯一去重，抵御供应商重试与重放。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS sys_event_outbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- 事件类型，例如 task.created、task.accepted。
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL DEFAULT 1,
    -- source_system 标识事件生产方；source_event_id 是生产方内部稳定的事件标识。
    source_system TEXT NOT NULL,
    source_event_id TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    trace_id TEXT NOT NULL DEFAULT '',
    correlation_id TEXT NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- pending -> delivering -> delivered/failed；failed 重试达到上限后进入 dead。
    event_status TEXT NOT NULL DEFAULT 'pending',
    attempts INTEGER NOT NULL DEFAULT 0,
    -- available_at 是下次可领取时间，失败重试按指数退避推进。
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- locked_until 是领取租约，Worker 崩溃后租约过期可被其他 Worker 重新领取。
    locked_until TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ,
    CONSTRAINT sys_event_outbox_status_check
        CHECK (event_status IN ('pending', 'delivering', 'delivered', 'failed', 'dead')),
    CONSTRAINT sys_event_outbox_version_check CHECK (event_version >= 1),
    CONSTRAINT sys_event_outbox_attempts_check CHECK (attempts >= 0),
    CONSTRAINT sys_event_outbox_payload_check CHECK (octet_length(payload::text) <= 65536),
    -- 生产方事件标识在租户与来源系统内唯一，防止重复追加同一业务事件。
    CONSTRAINT sys_event_outbox_source_unique UNIQUE (tenant_id, source_system, source_event_id)
);

-- 领取索引与领取 SQL 一致：只索引可领取状态，按可用时间与创建时间排序。
CREATE INDEX IF NOT EXISTS sys_event_outbox_claim_idx
    ON sys_event_outbox (event_status, available_at, created_at)
    WHERE event_status IN ('pending', 'failed');

-- 租户内事件列表按创建时间倒序、标识倒序做键集分页。
CREATE INDEX IF NOT EXISTS sys_event_outbox_tenant_created_idx
    ON sys_event_outbox (tenant_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS sys_event_outbox_tenant_status_created_idx
    ON sys_event_outbox (tenant_id, event_status, created_at DESC, id DESC);

-- 过期清理按终态与创建时间扫描。
CREATE INDEX IF NOT EXISTS sys_event_outbox_status_created_idx
    ON sys_event_outbox (event_status, created_at);

CREATE TABLE IF NOT EXISTS sys_event_inbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    consumer_name TEXT NOT NULL,
    event_id TEXT NOT NULL,
    source_system TEXT NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- received 表示已持久化，processed/failed 由消费者回写。
    event_status TEXT NOT NULL DEFAULT 'received',
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    CONSTRAINT sys_event_inbox_status_check
        CHECK (event_status IN ('received', 'processed', 'failed')),
    CONSTRAINT sys_event_inbox_payload_check CHECK (octet_length(payload::text) <= 65536),
    -- 同一消费者对同一事件只能处理一次。
    CONSTRAINT sys_event_inbox_unique UNIQUE (tenant_id, consumer_name, event_id)
);

CREATE INDEX IF NOT EXISTS sys_event_inbox_tenant_received_idx
    ON sys_event_inbox (tenant_id, received_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS sys_webhook_inbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    provider TEXT NOT NULL,
    external_event_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    event_version INTEGER NOT NULL,
    nonce TEXT NOT NULL,
    payload JSONB NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    processed_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    CONSTRAINT sys_webhook_inbox_version_check CHECK (event_version >= 1),
    CONSTRAINT sys_webhook_inbox_payload_check CHECK (octet_length(payload::text) <= 262144),
    -- 外部事件标识在同一租户与供应商内唯一，抵御重复回调与重放。
    CONSTRAINT sys_webhook_inbox_unique UNIQUE (tenant_id, provider, external_event_id)
);

CREATE INDEX IF NOT EXISTS sys_webhook_inbox_tenant_received_idx
    ON sys_webhook_inbox (tenant_id, received_at DESC, id DESC);

COMMIT;
