-- 阶段 5：任务下达与回执中心。
-- 任务与回执均以 tenant_id 强制隔离；任务保存当前状态与版本号，
-- 状态迁移在事务内对任务行加锁并校验版本，避免并发覆盖。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS tasks (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- 标题必须为 1..200 字节的合法 UTF-8，且不含换行或控制字符。
    title TEXT NOT NULL,
    -- 描述允许换行，最长 4000 字节。
    description TEXT NOT NULL DEFAULT '',
    assignee_user_id UUID NOT NULL,
    creator_user_id UUID NOT NULL,
    -- 状态机：pending -> submitted -> accepted/rejected；
    -- rejected 可重新提交回到 submitted；pending/submitted 可取消为 canceled。
    status TEXT NOT NULL DEFAULT 'pending',
    due_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    version INTEGER NOT NULL DEFAULT 1,
    CONSTRAINT tasks_title_check CHECK (octet_length(title) BETWEEN 1 AND 200),
    CONSTRAINT tasks_description_check CHECK (octet_length(description) <= 4000),
    CONSTRAINT tasks_status_check CHECK (status IN ('pending', 'submitted', 'accepted', 'rejected', 'canceled')),
    CONSTRAINT tasks_version_check CHECK (version >= 1),
    -- 复合唯一键供回执表做同租户外键，避免跨租户引用任务。
    CONSTRAINT tasks_tenant_id_unique UNIQUE (tenant_id, id)
);

-- 租户内任务列表按创建时间倒序、任务标识倒序做键集分页。
CREATE INDEX IF NOT EXISTS tasks_tenant_created_idx
    ON tasks (tenant_id, created_at DESC, id DESC);

-- 按状态过滤的列表查询。
CREATE INDEX IF NOT EXISTS tasks_tenant_status_created_idx
    ON tasks (tenant_id, status, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS task_receipts (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    task_id UUID NOT NULL,
    submitter_user_id UUID NOT NULL,
    -- 回执内容必须为 1..4000 字节的合法 UTF-8。
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT task_receipts_content_check CHECK (octet_length(content) BETWEEN 1 AND 4000),
    CONSTRAINT task_receipts_task_fk FOREIGN KEY (tenant_id, task_id)
        REFERENCES tasks (tenant_id, id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS task_receipts_tenant_task_created_idx
    ON task_receipts (tenant_id, task_id, created_at DESC, id DESC);

COMMIT;
