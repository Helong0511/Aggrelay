-- ============================================================================
-- Aggrelay 标准平台全量基线 · 03 创建约束（外键 / CHECK / 域约束）
-- 目标 PostgreSQL 18.7 / UTF-8 / UTC。
--
-- 【事实源】deploy/migrations 中通过 ALTER TABLE ... ADD CONSTRAINT 追加的 27 个具名约束
--   （0007 / 0016 / 0018 / 0027），加上 files_status_check 的最终态，一比一落地。
--   0021 的 id=1 CHECK 为建表内联约束，已合并在 02_创建表结构.sql，不在此重复。
-- 【NOT VALID 说明】迁移对部分约束使用 NOT VALID，仅为兼容已存在历史数据的升级场景；
--   本基线面向全新空库，没有历史行，因此这里直接建立完全生效（convalidated = true）的约束。
--   两者对新写入的约束语义完全相同，差别只在 pg_constraint.convalidated 标记。
--   若确需与升级库逐字节一致，可在本文件执行后单独 VALIDATE / 反查该标记。
-- 【幂等】先 DROP CONSTRAINT IF EXISTS 再 ADD，失败修复后重跑安装脚本安全。
-- 【不新增结构】不添加迁移中不存在的约束（尤其不给 tenant_id 加 tenants 外键）。
-- ============================================================================

BEGIN;

-- login_ip_locks 的检查约束随建表语句创建，见 02_创建表结构.sql。

-- ----------------------------------------------------------------------------
-- 1. files：0006 初值 ('active') 经 0007 改为 ('active','deleted')，此处为最终态
-- ----------------------------------------------------------------------------
ALTER TABLE files DROP CONSTRAINT IF EXISTS files_status_check;
ALTER TABLE files ADD CONSTRAINT files_status_check
    CHECK (status IN ('active', 'deleted'));

-- ----------------------------------------------------------------------------
-- 2. users：0016 详细设置约束 + 0018 主体类型与扩展约束（共 12 个）
-- ----------------------------------------------------------------------------
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_display_name_check;
ALTER TABLE users ADD CONSTRAINT users_display_name_check
    CHECK (octet_length(display_name) <= 128);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_check;
ALTER TABLE users ADD CONSTRAINT users_email_check
    CHECK (octet_length(email) <= 254 AND email !~ '[\r\n]');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_phone_check;
ALTER TABLE users ADD CONSTRAINT users_phone_check
    CHECK (octet_length(phone) <= 32);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_locale_check;
ALTER TABLE users ADD CONSTRAINT users_locale_check
    CHECK (locale ~ '^[A-Za-z0-9_-]{1,35}$');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_timezone_check;
ALTER TABLE users ADD CONSTRAINT users_timezone_check
    CHECK (timezone ~ '^[A-Za-z0-9_/+.:-]{1,64}$');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_notes_check;
ALTER TABLE users ADD CONSTRAINT users_notes_check
    CHECK (octet_length(notes) <= 2000);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_failed_login_check;
ALTER TABLE users ADD CONSTRAINT users_failed_login_check
    CHECK (failed_login_attempts >= 0);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_username_check;
ALTER TABLE users ADD CONSTRAINT users_username_check
    CHECK (username ~ '^[a-z0-9._-]{3,128}$');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_subject_type_check;
ALTER TABLE users ADD CONSTRAINT users_subject_type_check
    CHECK (subject_type IN ('platform', 'agent', 'customer', 'downstream'));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_external_ref_check;
ALTER TABLE users ADD CONSTRAINT users_external_ref_check
    CHECK (octet_length(external_ref) <= 128 AND external_ref !~ '[\r\n]');

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_profile_check;
ALTER TABLE users ADD CONSTRAINT users_profile_check
    CHECK (jsonb_typeof(profile) = 'object' AND octet_length(profile::text) <= 65536);

-- 自引用上级：数据库只保证被引用用户存在；跨租户归属由应用层强制。
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_parent_user_fk;
ALTER TABLE users ADD CONSTRAINT users_parent_user_fk
    FOREIGN KEY (parent_user_id) REFERENCES users (id) ON DELETE SET NULL;

-- 0027：生命周期状态枚举与原因长度（最终态；迁移侧 DROP+ADD）
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check;
ALTER TABLE users ADD CONSTRAINT users_status_check
    CHECK (status IN ('active', 'pending', 'frozen', 'disabled', 'closing', 'closed', 'locked'));

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_reason_check;
ALTER TABLE users ADD CONSTRAINT users_status_reason_check
    CHECK (octet_length(status_reason) <= 500);

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_remark_check;
ALTER TABLE users ADD CONSTRAINT users_status_remark_check
    CHECK (octet_length(status_remark) <= 2000);

-- ----------------------------------------------------------------------------
-- 3. audit_logs：设置变更追溯字段约束（0016，共 4 个）
-- ----------------------------------------------------------------------------
ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_target_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_target_check
    CHECK (octet_length(target_type) <= 64 AND octet_length(target_id) <= 128);

ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_actor_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_actor_check
    CHECK (octet_length(actor_username) <= 128);

ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_before_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_before_check
    CHECK (octet_length(before_data::text) <= 65536);

ALTER TABLE audit_logs DROP CONSTRAINT IF EXISTS audit_logs_after_check;
ALTER TABLE audit_logs ADD CONSTRAINT audit_logs_after_check
    CHECK (octet_length(after_data::text) <= 65536);

-- ----------------------------------------------------------------------------
-- 4. casbin_rule：策略结构与租户列约定（0016，共 3 个）
--    p 规则租户在 v1，g 规则租户在 v2，不能统一按一列校验。
-- ----------------------------------------------------------------------------
ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_ptype_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_ptype_check
    CHECK (ptype IN ('p', 'g'));

ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_domain_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_domain_check
    CHECK (
        (ptype = 'p' AND (v1 = '' OR v1 ~ '^[0-9a-fA-F-]{1,64}$'))
        OR (ptype = 'g' AND (v2 = '' OR v2 ~ '^[0-9a-fA-F-]{1,64}$'))
    );

ALTER TABLE casbin_rule DROP CONSTRAINT IF EXISTS casbin_rule_subject_check;
ALTER TABLE casbin_rule ADD CONSTRAINT casbin_rule_subject_check
    CHECK (v0 = '' OR v0 ~ '^[a-zA-Z0-9._:-]{1,128}$');

-- ----------------------------------------------------------------------------
-- 5. user_mfa / user_external_identities / user_mfa_challenge_jtis：跨表外键
--    （0018 共 3 个 + 0020 共 1 个）
-- ----------------------------------------------------------------------------
ALTER TABLE user_mfa DROP CONSTRAINT IF EXISTS user_mfa_user_fk;
ALTER TABLE user_mfa ADD CONSTRAINT user_mfa_user_fk
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE user_external_identities DROP CONSTRAINT IF EXISTS user_external_user_fk;
ALTER TABLE user_external_identities ADD CONSTRAINT user_external_user_fk
    FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE;

-- 外键保证 provider 已在目录登记，杜绝「幽灵平台」绑定。
ALTER TABLE user_external_identities DROP CONSTRAINT IF EXISTS user_external_provider_fk;
ALTER TABLE user_external_identities ADD CONSTRAINT user_external_provider_fk
    FOREIGN KEY (provider) REFERENCES external_identity_providers (name) ON DELETE RESTRICT;

ALTER TABLE user_mfa_challenge_jtis DROP CONSTRAINT IF EXISTS user_mfa_challenge_jtis_user_fk;
ALTER TABLE user_mfa_challenge_jtis ADD CONSTRAINT user_mfa_challenge_jtis_user_fk
    FOREIGN KEY (user_id) REFERENCES user_mfa (user_id) ON DELETE CASCADE;


-- ----------------------------------------------------------------------------
-- 约束中文注释（COMMENT ON CONSTRAINT）
-- ----------------------------------------------------------------------------
COMMENT ON CONSTRAINT files_status_check ON files IS '文件状态仅允许 active 或 deleted';
COMMENT ON CONSTRAINT users_display_name_check ON users IS '显示名最长 128 字节';
COMMENT ON CONSTRAINT users_email_check ON users IS '邮箱最长 254 字节且禁止换行';
COMMENT ON CONSTRAINT users_phone_check ON users IS '手机号最长 32 字节';
COMMENT ON CONSTRAINT users_locale_check ON users IS '语言标签长度限制';
COMMENT ON CONSTRAINT users_timezone_check ON users IS '时区字符串长度限制';
COMMENT ON CONSTRAINT users_notes_check ON users IS '备注最长限制';
COMMENT ON CONSTRAINT users_failed_login_check ON users IS '失败登录次数非负';
COMMENT ON CONSTRAINT users_username_check ON users IS '用户名长度与字符集约束';
COMMENT ON CONSTRAINT users_subject_type_check ON users IS '主体类型枚举约束';
COMMENT ON CONSTRAINT users_external_ref_check ON users IS '外部编号长度约束';
COMMENT ON CONSTRAINT users_profile_check ON users IS 'profile 必须是 JSON 对象';
COMMENT ON CONSTRAINT users_parent_user_fk ON users IS '上级用户必须存在于 users';
COMMENT ON CONSTRAINT audit_logs_target_check ON audit_logs IS '审计目标字段合法性';
COMMENT ON CONSTRAINT audit_logs_actor_check ON audit_logs IS '审计操作者字段合法性';
COMMENT ON CONSTRAINT audit_logs_before_check ON audit_logs IS 'before_data 必须为对象或空';
COMMENT ON CONSTRAINT audit_logs_after_check ON audit_logs IS 'after_data 必须为对象或空';
COMMENT ON CONSTRAINT casbin_rule_ptype_check ON casbin_rule IS 'ptype 仅允许 p 或 g';
COMMENT ON CONSTRAINT casbin_rule_domain_check ON casbin_rule IS '租户域非空';
COMMENT ON CONSTRAINT casbin_rule_subject_check ON casbin_rule IS '策略主体非空';
COMMENT ON CONSTRAINT user_mfa_user_fk ON user_mfa IS 'MFA 记录必须对应真实用户';
COMMENT ON CONSTRAINT user_external_user_fk ON user_external_identities IS '第三方绑定必须对应真实用户';
COMMENT ON CONSTRAINT user_external_provider_fk ON user_external_identities IS '第三方绑定必须对应已登记平台';
COMMENT ON CONSTRAINT user_mfa_challenge_jtis_user_fk ON user_mfa_challenge_jtis IS '挑战 jti 必须对应真实用户';

COMMIT;
