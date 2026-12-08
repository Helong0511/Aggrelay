package userx

import (
	"context"
	"fmt"
)

const lifecycleRevokedJTI = "revoked-by-lifecycle"

// InvalidateLoginChallenges 清除用户登录二步挑战态。
// 无 MFA 记录时视为成功；有记录时清空 last_challenge_jti，并写入作废占位 jti。
// 账户非 active 时 VerifyLoginMFA 本就会拒绝，本方法进一步缩短票据可用窗口。
func (s *Store) InvalidateLoginChallenges(ctx context.Context, tenantID, userID string) error {
	if s == nil || s.db == nil {
		return ErrInvalidArgument
	}
	if !validUUID(tenantID) || !validUUID(userID) {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启登录挑战作废事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx,
		`UPDATE user_mfa
         SET last_challenge_jti = '', last_login_step = 0, updated_at = NOW()
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID)
	if err != nil {
		return fmt.Errorf("清空登录挑战态失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取挑战态更新结果失败: %w", err)
	}
	if affected == 0 {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO user_mfa_challenge_jtis (user_id, tenant_id, jti)
         VALUES ($1::uuid, $2::uuid, $3)
         ON CONFLICT DO NOTHING`,
		userID, tenantID, lifecycleRevokedJTI); err != nil {
		return fmt.Errorf("写入挑战作废占位失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交登录挑战作废失败: %w", err)
	}
	return nil
}
