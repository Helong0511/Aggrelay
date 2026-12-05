-- 阶段 5：文件逻辑删除时间与到期物理清理。
-- deleted_at 记录逻辑删除时刻，后台任务据此判断是否超过保留期；
-- 部分索引只覆盖待清理的记录，避免全表扫描。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

ALTER TABLE files ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

-- 历史逻辑删除记录缺少删除时间，统一回填为当前时间，从本次迁移起重新计算保留期。
UPDATE files SET deleted_at = now() WHERE status = 'deleted' AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS files_deleted_at_idx
    ON files (deleted_at)
    WHERE status = 'deleted';

COMMIT;
