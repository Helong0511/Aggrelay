-- 阶段 4：初始化 Casbin 策略表。
-- 策略与角色绑定均为租户维度，租户标识写入字段后由模型 domain 匹配隔离。
-- 目标 PostgreSQL 16，数据库与连接字符集必须为 UTF-8。

BEGIN;

CREATE TABLE IF NOT EXISTS casbin_rule (
    id BIGSERIAL PRIMARY KEY,
    ptype VARCHAR(64) NOT NULL,
    v0 VARCHAR(256) NOT NULL DEFAULT '',
    v1 VARCHAR(256) NOT NULL DEFAULT '',
    v2 VARCHAR(256) NOT NULL DEFAULT '',
    v3 VARCHAR(256) NOT NULL DEFAULT '',
    v4 VARCHAR(256) NOT NULL DEFAULT '',
    v5 VARCHAR(256) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 同一策略或角色绑定只允许存在一行，避免重复授予。
CREATE UNIQUE INDEX IF NOT EXISTS casbin_rule_unique_idx
    ON casbin_rule (ptype, v0, v1, v2, v3, v4, v5);

COMMIT;
