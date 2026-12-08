-- ============================================================================
-- 开放 API Key 可选归属平台用户；用户生命周期收紧时联动吊销。
-- 说明：
--   1. owner_user_id 可空：空表示租户级密钥，不随单个用户状态变更。
--   2. 鉴权时若归属用户非 active / 已软删，拒绝调用（纵深防御）。
-- ============================================================================

BEGIN;

ALTER TABLE api_endpoint_keys
    ADD COLUMN IF NOT EXISTS owner_user_id UUID;

COMMENT ON COLUMN api_endpoint_keys.owner_user_id IS
    '可选归属平台用户；冻结/禁用/锁定/注销等收紧操作后联动吊销';

CREATE INDEX IF NOT EXISTS api_endpoint_keys_owner_idx
    ON api_endpoint_keys (tenant_id, owner_user_id)
    WHERE owner_user_id IS NOT NULL;

COMMIT;
