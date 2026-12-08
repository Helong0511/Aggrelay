-- ============================================================================
-- 0029 语义权限码进入功能点视图；支撑双轨 Authorize 与模块贡献清单。
-- 说明：
--   1. v_permission_catalog 增加 code 列（表已在 0026 具备）。
--   2. PostgreSQL 不允许 CREATE OR REPLACE VIEW 改变列名/顺序，须先 DROP。
--   3. 不改变 casbin_rule 事实源；Enforce 仍以 object+action 为准。
-- ============================================================================

BEGIN;

DROP VIEW IF EXISTS v_permission_catalog;

CREATE OR REPLACE VIEW v_permission_catalog AS
SELECT
    pc.id,
    pc.object,
    pc.action,
    pc.module,
    pc.label,
    pc.description,
    pc.is_sensitive,
    pc.enabled,
    pc.sort_order,
    pc.code,
    pc.created_at,
    pc.updated_at,
    EXISTS (
        SELECT 1 FROM casbin_rule c
        WHERE c.ptype = 'p' AND c.v2 = pc.object AND c.v3 = pc.action
    ) AS in_use
FROM permission_catalog pc;

COMMENT ON VIEW v_permission_catalog IS '功能点目录视图：含语义码与是否已被策略引用';

COMMIT;
