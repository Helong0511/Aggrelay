// Package access 定义统一访问控制链的接口边界。
//
// 目标检查顺序（后续 Sprint 逐步落地）：
//  1. JWT  2. 用户  3. 身份  4. 租户  5. 生产版本含模块
//  6. 租户授权  7. 主体分配  8. 角色操作  9. 数据范围  10. 模块可运行
//
// 当前仓库已具备 JWT + RBAC + security_epoch；本包先冻结错误码与请求上下文，
// 避免各业务 Handler 各自发明一套权限判断。
package access

import "context"

// 统一错误码（字符串形态，便于 HTTP 问题详情扩展）。
const (
	CodeModuleNotInRelease    = "MODULE_NOT_IN_RELEASE"
	CodeModuleNotEntitled     = "MODULE_NOT_ENTITLED"
	CodeModuleNotAssigned     = "MODULE_NOT_ASSIGNED"
	CodeModuleDisabled        = "MODULE_DISABLED"
	CodePermissionDenied      = "PERMISSION_DENIED"
	CodeResourceScopeDenied   = "RESOURCE_SCOPE_DENIED"
	CodeSubjectContextInvalid = "SUBJECT_CONTEXT_INVALID"
)

// Request 是一次业务访问的最小上下文。
type Request struct {
	TenantID   string
	UserID     string
	SubjectID  string
	ModuleCode string
	Object     string
	Action     string
	ResourceID string
}

// Decision 是访问裁决结果。
type Decision struct {
	Allowed bool
	Code    string
	Message string
}

// Checker 统一访问检查入口；完整实现随授权表与中间件演进。
type Checker interface {
	Check(ctx context.Context, req Request) Decision
}

// Deny 构造拒绝裁决。
func Deny(code, message string) Decision {
	return Decision{Allowed: false, Code: code, Message: message}
}

// Allow 构造通过裁决。
func Allow() Decision {
	return Decision{Allowed: true}
}
