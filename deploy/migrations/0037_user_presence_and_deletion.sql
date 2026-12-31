-- ============================================================================
-- 0037 用户在线会话追踪、超级管理员强制下线与彻底删除用户
--
-- 约定：
--   1. user_sessions 记录每次登录签发的访问令牌会话；认证请求刷新 last_seen_at，
--      在线判定要求 revoked_at IS NULL、expires_at > now() 且 last_seen_at 在活跃窗口内。
--   2. 强制下线 = 抬升 users.security_epoch + 撤销该用户全部会话，旧 JWT 立即失效。
--   3. 注销（close_confirm）保留业务历史与审计证据，仅清理身份凭据与角色绑定；
--      彻底删除（DELETE /api/v1/users/:id）在事务内物理删除该用户全部关联业务数据，
--      不可篡改的 user_status_logs 与 audit_logs / security_events 依法保留。
--   4. 权限点纯 additive；admin 基线 ON CONFLICT DO NOTHING。
-- ============================================================================

BEGIN;

CREATE TABLE IF NOT EXISTS user_sessions (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    user_id UUID NOT NULL,
    session_id TEXT NOT NULL,
    client_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
    login_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    revoke_reason TEXT NOT NULL DEFAULT '',
    CONSTRAINT user_sessions_session_id_key UNIQUE (session_id),
    CONSTRAINT user_sessions_session_id_check
        CHECK (octet_length(session_id) BETWEEN 8 AND 128),
    CONSTRAINT user_sessions_user_agent_check
        CHECK (octet_length(user_agent) <= 512),
    CONSTRAINT user_sessions_revoke_reason_check
        CHECK (octet_length(revoke_reason) <= 128)
);

CREATE INDEX IF NOT EXISTS user_sessions_tenant_user_active_idx
    ON user_sessions (tenant_id, user_id, last_seen_at DESC)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS user_sessions_tenant_expires_idx
    ON user_sessions (tenant_id, expires_at);

COMMENT ON TABLE user_sessions IS '登录会话与在线活跃追踪；强制下线/注销/删除时撤销';
COMMENT ON COLUMN user_sessions.session_id IS 'JWT 会话标识（sid 声明）';
COMMENT ON COLUMN user_sessions.last_seen_at IS '最近一次通过认证的请求时间，用于在线判定';
COMMENT ON COLUMN user_sessions.revoked_at IS '会话撤销时间；非空即不再有效';
COMMENT ON COLUMN user_sessions.revoke_reason IS '撤销原因码，如 force_logout / user_close / user_delete';

INSERT INTO permission_catalog (object, action, module, label, description, is_sensitive, sort_order, code)
VALUES
    ('/api/v1/users/sessions', 'GET', 'users', '在线会话查看',
     '查看指定用户的在线状态与活跃会话', false, 122, 'users:session:read'),
    ('/api/v1/users/force-logout', 'POST', 'users', '强制用户下线',
     '超级管理员立即吊销目标用户全部登录会话', true, 123, 'users:session:force-logout'),
    ('/api/v1/users/delete-preview', 'GET', 'users', '删除影响预览',
     '预览彻底删除用户将清理的关联数据量', false, 124, 'users:delete:preview'),
    ('/api/v1/users/delete', 'DELETE', 'users', '彻底删除用户',
     '超级管理员物理删除用户及其全部关联业务数据（极高风险）', true, 125, 'users:delete')
ON CONFLICT (object, action) DO NOTHING;

INSERT INTO casbin_rule (ptype, v0, v1, v2, v3)
SELECT 'p', 'admin', t.id::text, v.obj, v.act
FROM tenants t
CROSS JOIN (VALUES
    ('/api/v1/users/sessions', 'GET'),
    ('/api/v1/users/force-logout', 'POST'),
    ('/api/v1/users/delete-preview', 'GET'),
    ('/api/v1/users/delete', 'DELETE')
) AS v(obj, act)
WHERE NOT EXISTS (
    SELECT 1 FROM casbin_rule c
    WHERE c.ptype = 'p' AND c.v0 = 'admin' AND c.v1 = t.id::text
      AND c.v2 = v.obj AND c.v3 = v.act
)
ON CONFLICT DO NOTHING;

UPDATE casbin_policy_version SET version = version + 1, updated_at = now() WHERE id = 1;

COMMIT;
