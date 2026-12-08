package userlife

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidArgument      = errors.New("用户生命周期参数无效")
	ErrNotFound             = errors.New("用户不存在")
	ErrInvalidTransition    = errors.New("非法的用户状态迁移")
	ErrReasonRequired       = errors.New("状态变更原因至少需要 4 个字符")
	ErrConfirmationRequired = errors.New("状态变更需要明确确认")
	ErrLastAdmin            = errors.New("必须保留至少一名有效超级管理员")
	ErrForbidden            = errors.New("无权执行该用户生命周期操作")
	ErrSelfLockout          = errors.New("禁止操作自己进入不可登录状态")
	ErrTargetAdmin          = errors.New("非超级管理员不得收紧管理员账户")
	ErrCloseBlocked         = errors.New("账户注销被守卫阻断")
)

// InvalidTransitionError 携带被拒绝的来源状态与操作。
type InvalidTransitionError struct {
	FromStatus string
	Operation  string
}

func (e *InvalidTransitionError) Error() string {
	return fmt.Sprintf("%s: %s 不能执行 %s", ErrInvalidTransition, e.FromStatus, e.Operation)
}

func (e *InvalidTransitionError) Unwrap() error { return ErrInvalidTransition }

// CloseBlockedError 向 API 层暴露可安全展示的注销阻断项。
type CloseBlockedError struct {
	Blockers []CloseBlockerItem
}

func (e *CloseBlockedError) Error() string {
	return fmt.Sprintf("%s（%d 项）", ErrCloseBlocked, len(e.Blockers))
}

func (e *CloseBlockedError) Unwrap() error { return ErrCloseBlocked }
