-- ============================================================================
-- Aggrelay 标准平台全量基线 · 01 创建数据库与角色
-- 目标 PostgreSQL 18.7，数据库与连接字符集必须为 UTF-8，数据库时区必须为 UTC。
--
-- 【执行位置】本文件必须由数据库超级用户连接到 postgres 维护库执行，不能连到目标库执行。
--   CREATE DATABASE 不能在事务块内运行，因此本文件刻意不加 BEGIN / COMMIT。
-- 【事实源】deploy/migrations/0001~0024 + internal/migrate/migrate.go + configs/aggrelay-api.yaml.example
--   + docs/deployment/生产部署指南.md §4.4。此处只创建实例级对象，不创建任何业务表。
-- 【秘密边界】口令只从 psql 变量或环境变量注入，绝不写入仓库；母版不固化真实凭据。
-- 【扩展】PostgreSQL 13+ 在 pg_catalog 内置 gen_random_uuid()，本基线不依赖 pgcrypto。
--   若部署在更早版本，需由 DBA 单独执行 CREATE EXTENSION IF NOT EXISTS pgcrypto; 并重新评估。
-- ============================================================================

\set ON_ERROR_STOP on

-- 变量默认值；可在命令行用 -v 覆盖，例如：
--   sudo -u postgres psql -d postgres -v db_user=aggrelay_api -v db_name=aggrelay \
--        -v db_password="$(openssl rand -base64 24)" -f sql/01_创建数据库.sql
-- Windows 10/11 无 C.UTF-8 locale，显式覆盖：
--   psql ... -v db_locale=C -f sql/01_创建数据库.sql
\if :{?db_user}
\else
  \set db_user aggrelay_api
\endif
\if :{?db_name}
\else
  \set db_name aggrelay
\endif
\if :{?db_locale}
\else
  -- Ubuntu 22.04.5 用 C.UTF-8；Windows 需传 -v db_locale=C。
  \set db_locale C.UTF-8
\endif
\if :{?db_password}
\else
  -- 从环境变量读取；未设置时会在下面被拒绝，避免创建空口令角色。
  \set db_password `printf '%s' "${AGGRELAY_DB_PASSWORD:-}"`
\endif

-- 空口令/弱口令保护：用 \gset 生成布尔值，再交给 \if 判定。
SELECT CASE WHEN length(:'db_password') >= 16 THEN 'TRUE' ELSE 'FALSE' END AS password_ok \gset
\if :password_ok
\else
  \echo '错误：db_password 为空或短于 16 字符，请通过 -v 或 AGGRELAY_DB_PASSWORD 提供强口令'
  \quit 1
\endif

-- ----------------------------------------------------------------------------
-- 1. 应用登录角色：最小权限，不授予 SUPERUSER / CREATEDB / CREATEROLE
-- ----------------------------------------------------------------------------
CREATE ROLE :db_user LOGIN PASSWORD :'db_password'
    NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;

-- ----------------------------------------------------------------------------
-- 2. 应用数据库：UTF-8 + template0，显式 UTC 时区
--    LC_COLLATE / LC_CTYPE 默认 C.UTF-8（Ubuntu 22.04.5 可用）；
--    Windows 10/11 的 PostgreSQL 无 C.UTF-8，必须用 -v db_locale=C 覆盖为 C locale。
--    C 与 UTF8 编码可共存，且不改变业务时间列 TIMESTAMPTZ / UTC 语义。
-- ----------------------------------------------------------------------------
CREATE DATABASE :db_name
    OWNER :db_user
    ENCODING 'UTF8'
    LC_COLLATE :'db_locale'
    LC_CTYPE :'db_locale'
    TEMPLATE template0;

ALTER DATABASE :db_name SET timezone TO 'UTC';
ALTER DATABASE :db_name SET datestyle TO 'ISO, YMD';

-- 默认拒绝 PUBLIC 连接，只把 CONNECT / TEMPORARY 交给应用角色。
REVOKE ALL ON DATABASE :db_name FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE :db_name TO :db_user;

COMMENT ON DATABASE :db_name IS 'Aggrelay 标准平台业务库（PostgreSQL 18.7 / UTF-8 / UTC）';

-- ----------------------------------------------------------------------------
-- 3. 后续步骤（不在此文件内自动 \connect）
--    以应用角色重新连接到目标库后执行 install.sql；拆开两步是为了与 pg_hba 认证方式
--    无关，也避免超级用户会话误在目标库之外的库里建表。
-- ----------------------------------------------------------------------------
\echo '01_创建数据库.sql 完成：角色与数据库已创建。'
\echo '下一步：psql -h <host> -U <db_user> -d <db_name> -f sql/install.sql'
