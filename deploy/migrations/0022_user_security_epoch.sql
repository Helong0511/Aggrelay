-- 0022_user_security_epoch.sql
-- 用户安全纪元：禁用、改密或强制重置 MFA 后递增，使旧 JWT 立即失效。
-- 旧 JWT 不含 sev，解析值为 0，与数据库默认值 1 不匹配；升级后现有会话会统一失效。

BEGIN;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS security_epoch BIGINT NOT NULL DEFAULT 1;

COMMIT;
