-- ============================================================================
-- Aggrelay 标准平台全量基线 · 一键安装（目标库内执行）
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【前置】已由 01_创建数据库.sql 创建角色与数据库；本文件不含 CREATE DATABASE。
-- 【执行】在 sql/ 目录内或任何目录执行均可（使用 \ir 相对本脚本所在目录解析）：
--   psql -h <host> -U <db_user> -d <db_name> \
--        -v tenant_id=<UUID> -v tenant_slug=<slug> -f sql/install.sql
--   tenant_id 省略时使用 07_初始化数据.sql 中的示例 UUID，生产必须显式传入。
-- 【顺序】表 → 约束 → 索引 → 函数与事件 → 视图 → 初始化数据 → 迁移版本台账。
--   顺序不可颠倒：视图依赖基表与 provider 目录，策略依赖 permission_catalog，
--   台账让 aggrelay-migrate 认定 0001~0024 已应用，避免重复重放。
-- 【事务】每个被包含文件自带 BEGIN / COMMIT；\set ON_ERROR_STOP on 保证任一文件失败即停止。
-- 【验收】安装完成后必须执行 verify.sql；DDL 执行成功不等于结构验收通过。
-- 【升级】已有库的后续升级不要重跑本文件，改用 aggrelay-migrate。
-- 【角色】初始化后内置：超级管理员(admin)、管理员、财务、营运、操作员、代理、客户。
-- ============================================================================

\set ON_ERROR_STOP on

SELECT CASE WHEN current_database() IN ('postgres', 'template0', 'template1')
            THEN 'FALSE' ELSE 'TRUE' END AS db_ok \gset
\if :db_ok
\else
  \echo '错误：当前连接的是 postgres/template 维护库，请先 \connect 到业务库再执行 install.sql'
  \quit 1
\endif

\echo '=== [1/7] 创建表与字段（28 张，含 schema_migrations） ==='
\ir 02_创建表结构.sql
\echo '=== [2/7] 创建外键 / CHECK / 域约束 ==='
\ir 03_创建约束.sql
\echo '=== [3/7] 创建索引（含平台模块索引） ==='
\ir 04_创建索引.sql
\echo '=== [4/7] 创建函数与数据库事件（1 函数 + 12 触发器） ==='
\ir 05_创建函数与触发器.sql
\echo '=== [5/7] 创建只读脱敏视图（6 个） ==='
\ir 06_创建脱敏视图.sql
\echo '=== [6/7] 写入初始化数据（租户 / 七角色 / 功能点 / provider / 策略基线） ==='
\ir 07_初始化数据.sql
\echo '=== [7/7] 回填迁移版本台账与 SHA-256 ==='
\ir 08_迁移版本台账.sql

\echo '=== install.sql 完成 ==='
\echo '必须继续执行：psql -f sql/verify.sql  做结构验收'
\echo '创建首个超级管理员账号（二选一，勿手写明文口令）：'
\echo '  1) 推荐：./aggrelay-bootstrap -config ... -tenant <UUID> -username admin -role admin -password-stdin（口令由 stdin 输入）'
\echo '  2) SQL：先生成 Argon2id 哈希，再 psql -v admin_password_hash=... -f sql/09_创建超级管理员.sql'
