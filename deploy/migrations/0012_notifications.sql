-- 阶段 6：通知中心最小闭环。
-- Outbox Worker 投递任务事件后，由任务通知消费者写入本表；同一 (租户, 用户, 来源事件)
-- 只产生一条通知，抵御至少一次投递带来的重复。目标 PostgreSQL 16，字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS notifications (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- 通知接收人，查询强制携带，跨租户与不存在统一返回 404。
    user_id UUID NOT NULL,
    -- 通知类别，例如 task；预留扩展。
    category TEXT NOT NULL,
    -- 事件类型，例如 task.created、task.accepted。
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    body TEXT NOT NULL DEFAULT '',
    -- unread -> read；已读不删除，保留期到期后由后台清理。
    status TEXT NOT NULL DEFAULT 'unread',
    -- 来源事件标识，与 Outbox source_event_id 一致，用于去重。
    source_event_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    read_at TIMESTAMPTZ,
    CONSTRAINT notifications_status_check CHECK (status IN ('unread', 'read')),
    CONSTRAINT notifications_category_check CHECK (octet_length(category) BETWEEN 1 AND 64),
    CONSTRAINT notifications_type_check CHECK (octet_length(type) BETWEEN 1 AND 128),
    CONSTRAINT notifications_title_check CHECK (octet_length(title) BETWEEN 1 AND 200),
    CONSTRAINT notifications_body_check CHECK (octet_length(body) <= 2000),
    CONSTRAINT notifications_source_event_id_check
        CHECK (octet_length(source_event_id) BETWEEN 1 AND 200),
    -- 同一用户对同一来源事件只产生一条通知，消费者幂等的基础。
    CONSTRAINT notifications_user_event_unique UNIQUE (tenant_id, user_id, source_event_id)
);

-- 用户通知列表按创建时间倒序、标识倒序做键集分页。
CREATE INDEX IF NOT EXISTS notifications_tenant_user_created_idx
    ON notifications (tenant_id, user_id, created_at DESC, id DESC);

-- 未读计数与未读过滤走该索引。
CREATE INDEX IF NOT EXISTS notifications_tenant_user_status_created_idx
    ON notifications (tenant_id, user_id, status, created_at DESC, id DESC);

-- 后台保留期清理按创建时间扫描。
CREATE INDEX IF NOT EXISTS notifications_created_idx ON notifications (created_at);

COMMIT;
