-- 0020_mfa_challenge_jtis.sql
-- MFA 登录挑战 jti 全量记入已用表，避免只保留 last_challenge_jti 时旧票可重放。

CREATE TABLE IF NOT EXISTS user_mfa_challenge_jtis (
    user_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    jti TEXT NOT NULL,
    used_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, jti),
    CONSTRAINT user_mfa_challenge_jtis_jti_check
        CHECK (octet_length(jti) >= 8 AND octet_length(jti) <= 128)
);

ALTER TABLE user_mfa_challenge_jtis DROP CONSTRAINT IF EXISTS user_mfa_challenge_jtis_user_fk;
ALTER TABLE user_mfa_challenge_jtis ADD CONSTRAINT user_mfa_challenge_jtis_user_fk
    FOREIGN KEY (user_id) REFERENCES user_mfa (user_id) ON DELETE CASCADE;

CREATE INDEX IF NOT EXISTS user_mfa_challenge_jtis_tenant_used_idx
    ON user_mfa_challenge_jtis (tenant_id, used_at);

-- 把历史「最后一次」jti 迁入已用表，保持升级前后拒绝语义连续。
INSERT INTO user_mfa_challenge_jtis (user_id, tenant_id, jti)
SELECT user_id, tenant_id, last_challenge_jti
FROM user_mfa
WHERE last_challenge_jti <> ''
ON CONFLICT DO NOTHING;
