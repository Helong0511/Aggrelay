-- ============================================================================
-- Aggrelay 标准平台全量基线 · 09 创建超级管理员（角色校验 + 首个账号）
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【本文件解决什么】
--   07_初始化数据.sql 只写入「超级管理员」角色元数据与 Casbin p 策略，不写任何用户账号。
--   本文件提供「创建首个超级管理员账号」的完整 SQL：插入 users + 绑定 g 规则（用户→admin）。
--
-- 【为何不在 07 内置账号】
--   密码必须使用应用层 Argon2id 哈希（与 internal/auth/password.go 一致），SQL 不能手写明文口令，
--   也不能伪造不可验证的哈希。因此账号创建必须显式注入 password_hash。
--
-- 【两种创建方式（任选其一）】
--   A. 推荐命令（自动哈希口令、写 g 规则、补齐 admin 策略）：
--        printf '%s\n' '<强口令>' | ./aggrelay-bootstrap \
--            -config /etc/aggrelay/aggrelay-api.yaml \
--            -tenant <UUID> -username admin -role admin -password-stdin
--        （口令只经标准输入传入，禁止作为命令行参数，避免进入进程列表与命令历史）
--   B. 本 SQL（适合 DBA 离线建号；password_hash 须事先由 bootstrap/应用生成）：
--        psql -h <host> -U <db_user> -d <db_name> \
--          -v tenant_id=<租户UUID> \
--          -v admin_user_id=<新用户UUID> \
--          -v admin_username=admin \
--          -v admin_password_hash='$argon2id$v=19$m=19456,t=2,p=1$...' \
--          -f sql/09_创建超级管理员.sql
--
-- 【安全】
--   · 口令明文禁止出现在本文件、仓库、审计 before/after 中；
--   · 创建后请立即登录并强制改密 / 绑定谷歌验证码；
--   · 未传入 admin_password_hash 时，本脚本只校验「超级管理员」角色与策略，不插入账号。
-- 【幂等】角色校验可重复；账号插入按 (tenant_id, username) 唯一部分索引防重。
-- ============================================================================

\set ON_ERROR_STOP on

\if :{?tenant_id}
\else
  \set tenant_id '00000000-0000-0000-0000-000000000001'
\endif

\echo '=== [09] 校验超级管理员角色与最高权限策略 ==='

-- ----------------------------------------------------------------------------
-- 1. 确保「超级管理员」角色存在（name=admin，display_name=超级管理员）
-- ----------------------------------------------------------------------------
INSERT INTO roles (tenant_id, name, display_name, description, is_system, is_default, sort_order)
SELECT t.id,
       'admin',
       '超级管理员',
       '内置超级管理员：全部模块与任意用户安全凭据（谷歌验证密钥查看；密码/恢复码重置后一次性下发）',
       true,
       false,
       10
FROM tenants t
WHERE t.id = :'tenant_id'::uuid
  AND NOT EXISTS (
      SELECT 1 FROM roles r
      WHERE r.tenant_id = t.id AND r.name = 'admin' AND r.deleted_at IS NULL
  )
ON CONFLICT DO NOTHING;

UPDATE roles
SET display_name = '超级管理员',
    description = '内置超级管理员：全部模块与任意用户安全凭据（谷歌验证密钥查看；密码/恢复码重置后一次性下发）',
    is_system = true,
    is_default = false,
    sort_order = 10,
    updated_at = NOW()
WHERE tenant_id = :'tenant_id'::uuid
  AND name = 'admin'
  AND deleted_at IS NULL;

DO $$
DECLARE
    v_tenant UUID := :'tenant_id'::uuid;
    v_cnt INT;
BEGIN
    SELECT count(*) INTO v_cnt
    FROM roles
    WHERE tenant_id = v_tenant AND name = 'admin' AND display_name = '超级管理员' AND deleted_at IS NULL;
    IF v_cnt <> 1 THEN
        RAISE EXCEPTION '超级管理员角色未就绪：请先执行 07_初始化数据.sql（tenant_id=%）', v_tenant;
    END IF;
END;
$$;

-- ----------------------------------------------------------------------------
-- 2. 确保超级管理员拥有安全凭据最高权限（查看密钥 / 重置恢复码 / 清除 MFA）
-- ----------------------------------------------------------------------------
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', :'tenant_id', v.obj, v.act
FROM (VALUES
    ('/api/v1/user-security', 'GET'),
    ('/api/v1/user-security', 'PUT'),
    ('/api/v1/user-security', 'DELETE'),
    ('/api/v1/user-mfa', 'GET'),
    ('/api/v1/user-mfa', 'POST'),
    ('/api/v1/user-mfa', 'PUT'),
    ('/api/v1/user-mfa', 'DELETE'),
    ('/api/v1/users', 'GET'),
    ('/api/v1/users', 'POST'),
    ('/api/v1/users', 'PUT')
) AS v(obj, act)
ON CONFLICT DO NOTHING;

UPDATE casbin_policy_version SET version = version + 1, updated_at = NOW() WHERE id = 1;

\echo '超级管理员角色与关键最高权限策略已就绪。'

-- ----------------------------------------------------------------------------
-- 3. 可选：创建首个超级管理员用户账号并绑定 g 规则
-- ----------------------------------------------------------------------------
\if :{?admin_password_hash}
\else
  \echo '未传入 admin_password_hash —— 跳过账号插入。'
  \echo '请用 aggrelay-bootstrap 创建账号，或带 -v admin_password_hash=... 重跑本文件。'
  \quit 0
\endif

\if :{?admin_username}
\else
  \set admin_username admin
\endif
\if :{?admin_user_id}
\else
  SELECT gen_random_uuid()::text AS admin_user_id \gset
\endif
\if :{?admin_display_name}
\else
  \set admin_display_name 超级管理员
\endif

-- 拒绝空哈希 / 非 Argon2id 前缀，防止误写入不可登录账号
SELECT CASE
    WHEN length(:'admin_password_hash') < 40 THEN 'FALSE'
    WHEN :'admin_password_hash' NOT LIKE '$argon2id$%' THEN 'FALSE'
    ELSE 'TRUE'
END AS hash_ok \gset
\if :hash_ok
\else
  \echo '错误：admin_password_hash 必须是 Argon2id 编码（$argon2id$v=19$m=19456,t=2,p=1$...）'
  \quit 1
\endif

BEGIN;

-- 3.1 插入超级管理员用户（主体类型=platform；角色绑定另写 g 规则）
--     同租户同用户名已存在时跳过插入，下面统一回读真实 user_id。
INSERT INTO users (
    id, tenant_id, username, password_hash, status,
    display_name, subject_type, must_change_password, security_epoch
)
SELECT
    :'admin_user_id'::uuid,
    :'tenant_id'::uuid,
    :'admin_username',
    :'admin_password_hash',
    'active',
    :'admin_display_name',
    'platform',
    true,
    1
WHERE NOT EXISTS (
    SELECT 1 FROM users u
    WHERE u.tenant_id = :'tenant_id'::uuid
      AND u.username = :'admin_username'
      AND u.deleted_at IS NULL
);

-- 若用户名已存在则取现有 id，保证后续 g 绑定仍可用
SELECT id::text AS admin_user_id
FROM users
WHERE tenant_id = :'tenant_id'::uuid
  AND username = :'admin_username'
  AND deleted_at IS NULL
LIMIT 1 \gset

-- 3.2 绑定超级管理员角色：g 规则列序 = 用户, 角色, 租户
INSERT INTO casbin_rule (ptype, v0, v1, v2)
SELECT 'g', :'admin_user_id', 'admin', :'tenant_id'
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule
    WHERE ptype = 'g' AND v0 = :'admin_user_id' AND v1 = 'admin' AND v2 = :'tenant_id'
);

UPDATE casbin_policy_version SET version = version + 1, updated_at = NOW() WHERE id = 1;

COMMIT;

\echo '=== 超级管理员账号已创建/绑定 ==='
\echo 'tenant_id=' :tenant_id
\echo 'user_id=' :admin_user_id
\echo 'username=' :admin_username
\echo 'role=admin（超级管理员）；请立即登录改密并绑定谷歌验证码'
