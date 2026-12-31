package user

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

const listAllSelectQuery = `SELECT id::text, username, status, created_at, subject_type,
    failed_login_attempts, locked_until, COALESCE(display_name, ''), COALESCE(email, ''),
    last_login_at, security_epoch, COALESCE(status_reason, ''), status_until, deleted_at
FROM users
WHERE tenant_id = $1::uuid
AND ($2 = '' OR status = $2)
AND ($3 = '' OR POSITION(lower($3) IN lower(username)) > 0)`

const listAllByTenantQuery = listAllSelectQuery + `
ORDER BY created_at DESC, id DESC
LIMIT $4`

const listAllByTenantAfterQuery = listAllSelectQuery + `
AND (created_at, id) < ($4::timestamptz, $5::uuid)
ORDER BY created_at DESC, id DESC
LIMIT $6`

// ListAllByTenant 返回租户内全部用户摘要，包含已注销（deleted_at 非空）账户，
// 供用户管理页面完整展示生命周期状态。排序与游标规则与 ListByTenant 完全一致。
func (s *PostgresStore) ListAllByTenant(ctx context.Context, tenantID string, opts ListOptions) ([]Summary, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, ErrInvalidArgument
	}
	if opts.Limit < 1 || opts.Limit > MaxListLimit {
		return nil, fmt.Errorf("%w: 单页条数必须为 1..%d", ErrInvalidArgument, MaxListLimit)
	}
	username := strings.TrimSpace(opts.Username)
	if len(username) > 128 || !utf8.ValidString(username) {
		return nil, fmt.Errorf("%w: 用户名过滤必须为不超过 128 字节的合法 UTF-8", ErrInvalidArgument)
	}
	status := strings.TrimSpace(opts.Status)
	if status != "" && !validStatus(status) {
		return nil, fmt.Errorf("%w: 状态过滤值不受支持", ErrInvalidArgument)
	}
	fetch := opts.Limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if !opts.After.IsZero() && opts.AfterID != "" {
		if !validUUID(opts.AfterID) {
			return nil, fmt.Errorf("%w: 游标用户标识必须为 UUID", ErrInvalidArgument)
		}
		rows, err = s.db.QueryContext(ctx, listAllByTenantAfterQuery,
			tenantID, status, username, opts.After.UTC(), opts.AfterID, fetch)
	} else {
		rows, err = s.db.QueryContext(ctx, listAllByTenantQuery,
			tenantID, status, username, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询全量用户失败: %w", err)
	}
	defer rows.Close()
	out := make([]Summary, 0, fetch)
	for rows.Next() {
		var item Summary
		var lockedUntil, lastLoginAt, statusUntil, deletedAt sql.NullTime
		if err := rows.Scan(&item.ID, &item.Username, &item.Status, &item.CreatedAt,
			&item.SubjectType, &item.FailedLoginAttempts, &lockedUntil,
			&item.DisplayName, &item.Email, &lastLoginAt, &item.SecurityEpoch,
			&item.StatusReason, &statusUntil, &deletedAt); err != nil {
			return nil, fmt.Errorf("扫描全量用户失败: %w", err)
		}
		item.LockedUntil = nullableTime(lockedUntil)
		item.LastLoginAt = nullableTime(lastLoginAt)
		item.StatusUntil = nullableTime(statusUntil)
		item.DeletedAt = nullableTime(deletedAt)
		out = append(out, item)
	}
	return out, rows.Err()
}
