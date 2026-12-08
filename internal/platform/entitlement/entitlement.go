// Package entitlement 定义租户/主体模块授权模型。
//
// 模块授权 ≠ 角色操作权限 ≠ 数据范围权限。
// 本阶段仅固化概念与数据结构，运行时强制校验在后续 Sprint 接入 access 链。
package entitlement

import "time"

// Scope 授权作用范围。
type Scope string

const (
	ScopeTenant     Scope = "tenant"
	ScopeCustomer   Scope = "customer"   // 下游语境中的客户/渠道/商户侧主体
	ScopeAgent      Scope = "agent"
	ScopeDownstream Scope = "downstream" // 下游
	ScopeUser       Scope = "user"
)

// Grant 表示某范围内对某模块的授权记录。
type Grant struct {
	TenantID  string     `json:"tenant_id"`
	Module    string     `json:"module"`
	Scope     Scope      `json:"scope"`
	SubjectID string     `json:"subject_id,omitempty"`
	Enabled   bool       `json:"enabled"`
	NotBefore *time.Time `json:"not_before,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// ActiveAt 判断授权在指定时刻是否有效。
func (g Grant) ActiveAt(now time.Time) bool {
	if !g.Enabled || g.Module == "" || g.TenantID == "" {
		return false
	}
	if g.NotBefore != nil && now.Before(*g.NotBefore) {
		return false
	}
	if g.ExpiresAt != nil && !now.Before(*g.ExpiresAt) {
		return false
	}
	return true
}
