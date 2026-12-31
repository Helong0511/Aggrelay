package userlife

import (
	"context"
	"database/sql"
	"fmt"
)

// CloseGuard 是可插拔的注销前置检查。实现不得修改业务数据。
type CloseGuard interface {
	Name() string
	Check(ctx context.Context, tenantID, userID string) (CloseBlockers, error)
}

// CloseBlockerItem 描述一个注销阻断原因。
type CloseBlockerItem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Ref     string `json:"ref,omitempty"`
}

// CloseBlockers 是单个守卫的检查结果。
type CloseBlockers struct {
	Blocking bool               `json:"blocking"`
	Items    []CloseBlockerItem `json:"items"`
}

type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// LastAdminGuard 阻止租户最后一名 active admin 进入不可登录状态。
type LastAdminGuard struct {
	db queryRower
}

// NewLastAdminGuard 构造「必须保留至少一名有效超级管理员」的注销守卫。
func NewLastAdminGuard(db *sql.DB) *LastAdminGuard {
	return &LastAdminGuard{db: db}
}

func (g *LastAdminGuard) Name() string { return "last_active_admin" }

// g 规则列序与 rbac/casbin 约定一致：v0=用户, v1=角色, v2=租户。
const activeAdminCountQuery = `SELECT COUNT(DISTINCT u.id) FROM users u
JOIN casbin_rule r ON r.ptype = 'g' AND r.v0 = u.id::text
  AND r.v1 = 'admin' AND r.v2 = u.tenant_id::text
WHERE u.tenant_id = $1::uuid AND u.status = 'active' AND u.deleted_at IS NULL`

const targetActiveAdminQuery = `SELECT EXISTS (
SELECT 1 FROM users u
JOIN casbin_rule r ON r.ptype = 'g' AND r.v0 = u.id::text
  AND r.v1 = 'admin' AND r.v2 = u.tenant_id::text
WHERE u.tenant_id = $1::uuid AND u.id = $2::uuid
  AND u.status = 'active' AND u.deleted_at IS NULL
)`

// Check 实现 CloseGuard。
func (g *LastAdminGuard) Check(ctx context.Context, tenantID, userID string) (CloseBlockers, error) {
	if g == nil || g.db == nil {
		return CloseBlockers{}, fmt.Errorf("最后管理员守卫未配置")
	}
	return g.check(ctx, g.db, tenantID, userID)
}

func (g *LastAdminGuard) check(ctx context.Context, q queryRower, tenantID, userID string) (CloseBlockers, error) {
	var count int
	if err := q.QueryRowContext(ctx, activeAdminCountQuery, tenantID).Scan(&count); err != nil {
		return CloseBlockers{}, fmt.Errorf("统计有效超级管理员失败: %w", err)
	}
	var targetIsActiveAdmin bool
	if err := q.QueryRowContext(ctx, targetActiveAdminQuery, tenantID, userID).
		Scan(&targetIsActiveAdmin); err != nil {
		return CloseBlockers{}, fmt.Errorf("检查目标超级管理员失败: %w", err)
	}
	if targetIsActiveAdmin && count <= 1 {
		return CloseBlockers{
			Blocking: true,
			Items: []CloseBlockerItem{{
				Code:    "last_active_admin",
				Message: ErrLastAdmin.Error(),
				Ref:     userID,
			}},
		}, nil
	}
	return CloseBlockers{}, nil
}
