package authz

import (
	"context"
	"database/sql"
	"fmt"
)

const (
	currentPolicyVersionQuery = `SELECT version FROM casbin_policy_version WHERE id = 1`
	bumpPolicyVersionQuery    = `UPDATE casbin_policy_version
SET version = version + 1, updated_at = now()
WHERE id = 1
RETURNING version`
)

// PolicyVersion 是 Casbin 策略的数据库版本号，用于多实例失效通知。
type PolicyVersion struct {
	db *sql.DB
}

// NewPolicyVersion 构造策略版本存储。
func NewPolicyVersion(db *sql.DB) *PolicyVersion {
	return &PolicyVersion{db: db}
}

// Current 返回数据库中的当前策略版本。
func (v *PolicyVersion) Current(ctx context.Context) (int64, error) {
	if v == nil || v.db == nil {
		return 0, nil
	}
	var version int64
	if err := v.db.QueryRowContext(ctx, currentPolicyVersionQuery).Scan(&version); err != nil {
		return 0, fmt.Errorf("读取 Casbin 策略版本失败: %w", err)
	}
	return version, nil
}

// Bump 原子递增策略版本，并返回递增后的值。
func (v *PolicyVersion) Bump(ctx context.Context) (int64, error) {
	if v == nil || v.db == nil {
		return 0, nil
	}
	var version int64
	if err := v.db.QueryRowContext(ctx, bumpPolicyVersionQuery).Scan(&version); err != nil {
		return 0, fmt.Errorf("递增 Casbin 策略版本失败: %w", err)
	}
	return version, nil
}

// BumpTx 在业务事务内递增策略版本，保证策略与版本同时提交。
func (v *PolicyVersion) BumpTx(ctx context.Context, tx *sql.Tx) (int64, error) {
	if v == nil || tx == nil {
		return 0, nil
	}
	var version int64
	if err := tx.QueryRowContext(ctx, bumpPolicyVersionQuery).Scan(&version); err != nil {
		return 0, fmt.Errorf("事务内递增 Casbin 策略版本失败: %w", err)
	}
	return version, nil
}
