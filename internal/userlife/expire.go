package userlife

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// DefaultExpireBatch 单次扫描并解冻的最大账户数，避免长事务。
const DefaultExpireBatch = 100

// DefaultExpireReason 自动解冻写入状态流水的原因文案。
const DefaultExpireReason = "冻结期限已到，系统自动解冻"

// ReleaseExpiredFreezes 将 status=frozen 且 status_until 已到期的账户解冻为 active。
// 走统一 Transition（抬升 security_epoch、写流水）；返回成功解冻条数。
func (s *PostgresStore) ReleaseExpiredFreezes(ctx context.Context, now time.Time, limit int) (int, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = DefaultExpireBatch
	}
	if limit > 500 {
		limit = 500
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT tenant_id::text, id::text
FROM users
WHERE status = $1
  AND status_until IS NOT NULL
  AND status_until <= $2
  AND deleted_at IS NULL
ORDER BY status_until ASC
LIMIT $3`, StatusFrozen, now, limit)
	if err != nil {
		return 0, fmt.Errorf("扫描到期冻结账户失败: %w", err)
	}
	defer rows.Close()

	type target struct{ tenantID, userID string }
	targets := make([]target, 0, limit)
	for rows.Next() {
		var item target
		if err := rows.Scan(&item.tenantID, &item.userID); err != nil {
			return 0, fmt.Errorf("读取到期冻结账户失败: %w", err)
		}
		targets = append(targets, item)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("遍历到期冻结账户失败: %w", err)
	}

	released := 0
	for _, item := range targets {
		if ctx.Err() != nil {
			return released, ctx.Err()
		}
		_, err := s.Transition(ctx, TransitionInput{
			TenantID:         item.tenantID,
			UserID:           item.userID,
			Operation:        OperationUnfreeze,
			Reason:           DefaultExpireReason,
			Remark:           "source=scheduler.auto_unfreeze",
			Confirm:          true,
			OperatorUsername: "system.scheduler",
			RequestID:        "auto-unfreeze-" + uuid.NewString(),
			ActorIsAdmin:     true,
		})
		if err != nil {
			// 并发人工解冻或状态已变时跳过，不阻断整批。
			logx.Infof("自动解冻跳过 tenant=%s user=%s: %v", item.tenantID, item.userID, err)
			continue
		}
		released++
	}
	return released, nil
}
