-- 0021_casbin_policy_version.sql
-- 单行策略版本表：任一实例修改 Casbin 事实后递增，其他实例据此重新加载。

CREATE TABLE IF NOT EXISTS casbin_policy_version (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    version BIGINT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO casbin_policy_version (id, version)
VALUES (1, 1)
ON CONFLICT (id) DO NOTHING;
