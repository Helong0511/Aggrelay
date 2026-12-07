-- ============================================================================
-- Aggrelay 标准平台全量基线 · 一键安装（目标库内执行）
-- 目标 PostgreSQL 16 / UTF-8 / UTC。
--
-- 【前置】已由 01_create_database.sql 创建角色与数据库；本文件不含 CREATE DATABASE。
-- 【执行】在 sql/ 目录内或任何目录执行均可（使用 \ir 相对本脚本所在目录解析）：
--   psql -h <host> -U <db_user> -d <db_name> \
--        -v tenant_id=<UUID> -v tenant_slug=<slug> -f sql/install.sql
--   tenant_id 省略时使用 07_seed_data.sql 中的示例 UUID，生产必须显式传入。
-- 【顺序】表 → 约束 → 索引 → 函数与事件 → 视图 → 初始化数据 → 迁移版本台账。
--   顺序不可颠倒：视图依赖基表与 provider 目录，策略依赖 permission_catalog，
--   台账让 aggrelay-migrate 认定 0001~0019 已应用，避免重复重放。
-- 【事务】每个被包含文件自带 BEGIN / COMMIT；\set ON_ERROR_STOP on 保证任一文件失败即停止。
--   已成功提交的文件都是幂等语句，修复后直接重跑 install.sql 即可，不需要手工回滚。
-- 【验收】安装完成后必须执行 verify.sql；DDL 执行成功不等于结构验收通过。
-- 【升级】已有库的后续升级不要重跑本文件，改用 aggrelay-migrate：
--   ./aggrelay-migrate -config /etc/aggrelay/aggrelay-api.yaml -dir deploy/migrations
-- ============================================================================

\set ON_ERROR_STOP on

-- 防止误在维护库 / 模板库里建表。
SELECT CASE WHEN current_database() IN ('postgres', 'template0', 'template1')
            THEN 'FALSE' ELSE 'TRUE' END AS db_ok \gset
\if :db_ok
\else
  \echo '错误：当前连接的是 postgres/template 维护库，请先 \connect 到业务库再执行 install.sql'
  \quit 1
\endif

\echo '=== [1/7] 创建表与字段（22 张，含 schema_migrations） ==='
\ir 02_create_tables.sql
\echo '=== [2/7] 创建外键 / CHECK / 域约束（23 个追加约束） ==='
\ir 03_create_constraints.sql
\echo '=== [3/7] 创建索引（47 个） ==='
\ir 04_create_indexes.sql
\echo '=== [4/7] 创建函数与数据库事件（1 函数 + 11 触发器） ==='
\ir 05_create_functions_triggers.sql
\echo '=== [5/7] 创建只读脱敏视图（6 个） ==='
\ir 06_create_views.sql
\echo '=== [6/7] 写入初始化数据（租户 / 角色 / 功能点 / provider / 策略基线） ==='
\ir 07_seed_data.sql
\echo '=== [7/7] 回填迁移版本台账与 SHA-256 ==='
\ir 08_migration_ledger.sql

\echo '=== install.sql 完成 ==='
\echo '必须继续执行：psql -f sql/verify.sql  做结构验收'
\echo '随后用 aggrelay-bootstrap 创建首个管理员（不要手写 SQL 插入密码哈希）'
