package app

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/user"
	"aggrelay/internal/userlife"
)

// afterLifecycleTransition 在状态提交后同步吊销会话并按需清理注销账户的身份凭据。
// 注销仅清理凭据、授权与待处理队列，保留文件/任务/审计等历史用于合规追溯；
// 与 DELETE /api/v1/users/:id 的物理删除语义严格区分。
func afterLifecycleTransition(
	ctx context.Context, db *sql.DB, sessions *user.SessionStore,
	tenantID, userID, operation string,
	invalidateChallenges func(context.Context, string, string) error,
	revokeAPIKeys func(context.Context, string, string) (int64, error),
) error {
	if err := invalidateChallenges(ctx, tenantID, userID); err != nil {
		return err
	}
	if !userlife.IsRestrictiveOperation(operation) {
		return nil
	}
	if _, err := sessions.RevokeUser(ctx, tenantID, userID, user.RevokeReasonUserClose); err != nil {
		logx.WithContext(ctx).Errorf("状态变更后撤销在线会话失败: %v", err)
	}
	if _, err := revokeAPIKeys(ctx, tenantID, userID); err != nil {
		logx.WithContext(ctx).Errorf("状态变更后吊销开放 API 密钥失败: %v", err)
	}
	if operation == userlife.OperationCloseConfirm {
		if err := cleanupClosedAccount(ctx, db, tenantID, userID); err != nil {
			return fmt.Errorf("清理已注销账户凭据失败: %w", err)
		}
	}
	return nil
}

// closeCleanupStatements 按依赖顺序清理已注销账户的凭据、授权与临时队列。
var closeCleanupStatements = []string{
	`DELETE FROM user_mfa_challenge_jtis WHERE tenant_id = $1::uuid AND user_id = $2::uuid`,
	`DELETE FROM user_mfa WHERE tenant_id = $1::uuid AND user_id = $2::uuid`,
	`DELETE FROM user_external_identities WHERE tenant_id = $1::uuid AND user_id = $2::uuid`,
	`DELETE FROM api_endpoint_keys WHERE tenant_id = $1::uuid AND owner_user_id = $2::uuid`,
	`DELETE FROM upload_parts WHERE upload_id IN (
        SELECT id FROM upload_sessions WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid)`,
	`DELETE FROM upload_sessions WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid`,
	`DELETE FROM notifications WHERE tenant_id = $1::uuid AND user_id = $2::uuid`,
	`DELETE FROM casbin_rule WHERE ptype = 'g' AND v0 = $2::text AND v2 = $1::text`,
}

func cleanupClosedAccount(ctx context.Context, db *sql.DB, tenantID, userID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range closeCleanupStatements {
		if _, err := tx.ExecContext(ctx, stmt, tenantID, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
