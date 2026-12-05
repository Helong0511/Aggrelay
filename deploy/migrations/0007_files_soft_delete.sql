-- 阶段 5：文件逻辑删除。
-- 0006 的状态约束仅允许 active；删除采用逻辑删除，需放开 deleted 状态。
-- 删除后元数据保留用于审计与追溯，磁盘对象由应用层清理。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

ALTER TABLE files DROP CONSTRAINT IF EXISTS files_status_check;
ALTER TABLE files ADD CONSTRAINT files_status_check CHECK (status IN ('active', 'deleted'));

COMMIT;
