package userlife

import (
	"context"
	"errors"
	"fmt"
)

// SecurityEpochBumper 是会话失效所需的最小持久化接口。
type SecurityEpochBumper interface {
	BumpSecurityEpoch(ctx context.Context, tenantID, userID string) error
}

// SessionRevoker 统一吊销某用户的现有会话。
type SessionRevoker interface {
	RevokeUserSessions(ctx context.Context, tenantID, userID string) error
}

// SessionRevokeHook 可用于清理 MFA 票据、缓存或断开长连接。
// hook 在安全纪元成功抬升后运行，因此失败时旧 JWT 仍然已经失效。
type SessionRevokeHook func(ctx context.Context, tenantID, userID string) error

type epochSessionRevoker struct {
	bumper SecurityEpochBumper
	hooks  []SessionRevokeHook
}

// NewSessionRevoker 创建以 security_epoch 为主路径的会话吊销器。
func NewSessionRevoker(bumper SecurityEpochBumper, hooks ...SessionRevokeHook) SessionRevoker {
	return &epochSessionRevoker{bumper: bumper, hooks: append([]SessionRevokeHook(nil), hooks...)}
}

func (r *epochSessionRevoker) RevokeUserSessions(
	ctx context.Context, tenantID, userID string,
) error {
	if r == nil || r.bumper == nil {
		return fmt.Errorf("%w: 未配置安全纪元存储", ErrInvalidArgument)
	}
	if err := r.bumper.BumpSecurityEpoch(ctx, tenantID, userID); err != nil {
		return err
	}
	var hookErrors []error
	for _, hook := range r.hooks {
		if hook == nil {
			continue
		}
		if err := hook(ctx, tenantID, userID); err != nil {
			hookErrors = append(hookErrors, err)
		}
	}
	if len(hookErrors) > 0 {
		return fmt.Errorf("安全纪元已抬升，但附加会话吊销失败: %w", errors.Join(hookErrors...))
	}
	return nil
}
