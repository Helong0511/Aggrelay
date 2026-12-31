// 用户生命周期状态机、保护规则与持久化能力。

package userlife

import (
	"time"
)

// 用户生命周期状态。locked_until 是独立的临时登录锁，不属于此状态机。
const (
	StatusActive   = "active"
	StatusPending  = "pending"
	StatusFrozen   = "frozen"
	StatusDisabled = "disabled"
	StatusClosing  = "closing"
	StatusClosed   = "closed"
	StatusLocked   = "locked"
)

// 生命周期操作。
const (
	OperationFreeze        = "freeze"
	OperationUnfreeze      = "unfreeze"
	OperationDisable       = "disable"
	OperationRestore       = "restore"
	OperationLock          = "lock"
	OperationCloseRequest  = "close_request"
	OperationCloseCancel   = "close_cancel"
	OperationCloseConfirm  = "close_confirm"
	OperationRestoreClosed = "restore_closed"
)

// 只读：包内初始化后禁止修改（含嵌套层级），避免并发写入触发 panic 或配置漂移。
var transitionTable = map[string]map[string]string{
	StatusActive: {
		OperationFreeze:       StatusFrozen,
		OperationDisable:      StatusDisabled,
		OperationLock:         StatusLocked,
		OperationCloseRequest: StatusClosing,
	},
	StatusFrozen: {
		OperationUnfreeze:     StatusActive,
		OperationDisable:      StatusDisabled,
		OperationCloseRequest: StatusClosing,
	},
	StatusDisabled: {
		OperationRestore:      StatusActive,
		OperationCloseRequest: StatusClosing,
	},
	StatusLocked: {
		OperationRestore:      StatusActive,
		OperationDisable:      StatusDisabled,
		OperationCloseRequest: StatusClosing,
	},
	StatusClosing: {
		// Store 会优先恢复 close_request 日志记录的来源状态；找不到时回到 active。
		OperationCloseCancel:  StatusActive,
		OperationCloseConfirm: StatusClosed,
	},
	StatusClosed: {
		OperationRestoreClosed: StatusPending,
	},
}

// IsValidStatus 判断值是否为规范生命周期状态。
func IsValidStatus(status string) bool {
	switch status {
	case StatusActive, StatusPending, StatusFrozen, StatusDisabled, StatusClosing,
		StatusClosed, StatusLocked:
		return true
	default:
		return false
	}
}

// CanLogin 只判断生命周期状态；active 是唯一可登录状态。
func CanLogin(status string) bool { return status == StatusActive }

// IsLoginAllowed 判断完整用户侧登录条件（租户状态应由认证调用方另行校验）。
func IsLoginAllowed(status string, lockedUntil, deletedAt *time.Time, now time.Time) bool {
	if !CanLogin(status) || deletedAt != nil {
		return false
	}
	return lockedUntil == nil || !lockedUntil.After(now)
}

// NextStatus 返回指定操作的目标状态；未登记的跳转一律拒绝。
func NextStatus(fromStatus, operation string) (string, error) {
	operations, ok := transitionTable[fromStatus]
	if !ok {
		return "", &InvalidTransitionError{FromStatus: fromStatus, Operation: operation}
	}
	toStatus, ok := operations[operation]
	if !ok {
		return "", &InvalidTransitionError{FromStatus: fromStatus, Operation: operation}
	}
	return toStatus, nil
}

// AllowedTransitions 返回状态可执行操作的副本，防止调用方改写领域状态机。
func AllowedTransitions(status string) map[string]string {
	out := make(map[string]string)
	for operation, target := range transitionTable[status] {
		out[operation] = target
	}
	return out
}

// IsRestrictiveOperation 表示操作会收紧账户访问能力。
func IsRestrictiveOperation(operation string) bool {
	switch operation {
	case OperationFreeze, OperationDisable, OperationLock, OperationCloseRequest,
		OperationCloseConfirm:
		return true
	default:
		return false
	}
}

// IsAdminOnlyOperation 表示默认只允许超级管理员执行的极高风险操作。
func IsAdminOnlyOperation(operation string) bool {
	return operation == OperationCloseConfirm || operation == OperationRestoreClosed
}
