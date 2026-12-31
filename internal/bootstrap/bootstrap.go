// Package bootstrap 提供离线首个管理员引导，避免内置任何默认账号或密码。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
	"aggrelay/internal/user"
)

const (
	// DefaultRoleName 是引导命令默认绑定的管理员角色名。
	DefaultRoleName  = "admin"
	minPasswordRunes = 8
	maxPasswordBytes = 1024
)

// Permission 是一条待授予的对象与动作。
type Permission struct {
	Object string
	Action string
}

// DefaultAdminPermissions 返回管理员角色所需的最小 API 权限集合。
// 与 HTTP 路由上的 RequirePermission 对象、动作保持一致。
func DefaultAdminPermissions() []Permission {
	return []Permission{
		{Object: "/api/v1/users", Action: "GET"},
		{Object: "/api/v1/users", Action: "POST"},
		{Object: "/api/v1/users/login-locks", Action: "GET"},
		{Object: "/api/v1/users/login-unlock", Action: "POST"},
		{Object: "/api/v1/registrations", Action: "GET"},
		{Object: "/api/v1/registrations", Action: "POST"},
		{Object: "/api/v1/authz/roles", Action: "GET"},
		{Object: "/api/v1/authz/roles", Action: "POST"},
		{Object: "/api/v1/authz/roles", Action: "DELETE"},
		{Object: "/api/v1/authz/permissions", Action: "GET"},
		{Object: "/api/v1/authz/permissions", Action: "POST"},
		{Object: "/api/v1/authz/permissions", Action: "DELETE"},
		{Object: "/api/v1/files", Action: "GET"},
		{Object: "/api/v1/files", Action: "POST"},
		{Object: "/api/v1/files", Action: "PUT"},
		{Object: "/api/v1/files", Action: "DELETE"},
		{Object: "/api/v1/tasks", Action: "GET"},
		{Object: "/api/v1/tasks", Action: "POST"},
		{Object: "/api/v1/tasks/approve", Action: "POST"},
		{Object: "/api/v1/events", Action: "GET"},
		{Object: "/api/v1/events", Action: "POST"},
		{Object: "/api/v1/notifications", Action: "GET"},
		{Object: "/api/v1/notifications", Action: "POST"},
		// 可配置接口：与 0016 功能清单、0017 admin 策略基线同源。
		{Object: "/api/v1/users", Action: "PUT"},
		{Object: "/api/v1/authz/roles", Action: "PUT"},
		{Object: "/api/v1/authz/permissions", Action: "PUT"},
		{Object: "/api/v1/roles", Action: "GET"},
		{Object: "/api/v1/roles", Action: "POST"},
		{Object: "/api/v1/roles", Action: "PUT"},
		{Object: "/api/v1/roles", Action: "DELETE"},
		{Object: "/api/v1/permission-catalog", Action: "GET"},
		{Object: "/api/v1/permission-catalog", Action: "PUT"},
		{Object: "/api/v1/audit-logs", Action: "GET"},
		{Object: "/api/v1/platform/modules", Action: "GET"},
		// 系统设置 / 定时任务 / 开放 API
		{Object: "/api/v1/system/resource-schedule", Action: "GET"},
		{Object: "/api/v1/system/settings", Action: "GET"},
		{Object: "/api/v1/system/settings", Action: "PUT"},
		{Object: "/api/v1/scheduler/jobs", Action: "GET"},
		{Object: "/api/v1/scheduler/jobs", Action: "POST"},
		{Object: "/api/v1/scheduler/jobs", Action: "PUT"},
		{Object: "/api/v1/scheduler/jobs", Action: "DELETE"},
		{Object: "/api/v1/open-api/endpoints", Action: "GET"},
		{Object: "/api/v1/open-api/endpoints", Action: "POST"},
		{Object: "/api/v1/open-api/endpoints", Action: "PUT"},
		{Object: "/api/v1/open-api/endpoints", Action: "DELETE"},
		// 用户主体类型、谷歌验证码与其它平台授权登录信息。
		{Object: "/api/v1/user-extensions", Action: "GET"},
		{Object: "/api/v1/user-extensions", Action: "PUT"},
		{Object: "/api/v1/user-mfa", Action: "GET"},
		{Object: "/api/v1/user-mfa", Action: "POST"},
		{Object: "/api/v1/user-mfa", Action: "PUT"},
		{Object: "/api/v1/user-mfa", Action: "DELETE"},
		{Object: "/api/v1/user-external-identities", Action: "GET"},
		{Object: "/api/v1/user-external-identities", Action: "POST"},
		{Object: "/api/v1/user-external-identities", Action: "PUT"},
		{Object: "/api/v1/user-external-identities", Action: "DELETE"},
		// 超级管理员安全凭据：查看谷歌验证密钥；重置恢复码；清除 MFA。
		{Object: "/api/v1/user-security", Action: "GET"},
		{Object: "/api/v1/user-security", Action: "PUT"},
		{Object: "/api/v1/user-security", Action: "DELETE"},
		// 用户生命周期：查询、常规状态迁移与高风险注销恢复。
		{Object: "/api/v1/user-lifecycle", Action: "GET"},
		{Object: "/api/v1/user-lifecycle/freeze", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/unfreeze", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/disable", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/restore", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/lock", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/close", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/close-confirm", Action: "POST"},
		{Object: "/api/v1/user-lifecycle/restore-closed", Action: "POST"},
		// 在线会话、强制下线与彻底删除用户（仅超级管理员）。
		{Object: "/api/v1/users/sessions", Action: "GET"},
		{Object: "/api/v1/users/force-logout", Action: "POST"},
		{Object: "/api/v1/users/delete-preview", Action: "GET"},
		{Object: "/api/v1/users/delete", Action: "DELETE"},
		{Object: "/api/v1/telegram/settings", Action: "GET"},
		{Object: "/api/v1/telegram/settings", Action: "PUT"},
		{Object: "/api/v1/telegram/test", Action: "POST"},
	}
}

// UserStore 抽象引导所需的用户读写，*user.PostgresStore 已实现。
type UserStore interface {
	FindByUsername(ctx context.Context, tenantID, username string) (*user.User, error)
	Create(ctx context.Context, u *user.User) error
}

// Enforcer 抽象引导所需的授权变更，*authz.Enforcer 已实现。
type Enforcer interface {
	GrantRole(tenantID, userID, role string) error
	GrantPermission(tenantID, role, obj, act string) error
}

// Options 是引导输入。Password 仅用于创建新用户，复用已有用户时忽略。
type Options struct {
	TenantID    string
	Username    string
	Password    string
	Role        string
	Permissions []Permission
}

// Result 描述引导结果，不包含密码或哈希。
type Result struct {
	TenantID string
	UserID   string
	Username string
	Role     string
	Created  bool
	Granted  int
}

// Run 创建或复用首个管理员用户，绑定角色并授予权限。重复执行结果一致。
func Run(ctx context.Context, store UserStore, enforcer Enforcer, opts Options) (*Result, error) {
	if store == nil || enforcer == nil {
		return nil, errors.New("引导依赖不能为空")
	}
	tenant, err := uuid.Parse(strings.TrimSpace(opts.TenantID))
	if err != nil {
		return nil, fmt.Errorf("租户标识必须为 UUID: %w", err)
	}
	username, ok := user.NormalizeUsername(opts.Username)
	if !ok {
		return nil, errors.New("用户名必须为 3..128 字节，且仅含小写字母、数字、点、下划线或连字符")
	}
	role, ok := authz.NormalizeRole(opts.Role)
	if !ok {
		return nil, errors.New("角色名必须为 1..64 字节，且仅含小写字母、数字、点、下划线或连字符")
	}

	permissions := opts.Permissions
	if len(permissions) == 0 {
		permissions = DefaultAdminPermissions()
	}
	normalized := make([]Permission, 0, len(permissions))
	for _, p := range permissions {
		obj, act, ok := authz.NormalizePermission(p.Object, p.Action)
		if !ok {
			return nil, fmt.Errorf("权限对象或动作无效: %q %q", p.Object, p.Action)
		}
		normalized = append(normalized, Permission{Object: obj, Action: act})
	}

	tenantID := tenant.String()
	target, created, err := loadOrCreateUser(ctx, store, tenantID, username, opts.Password)
	if err != nil {
		return nil, err
	}

	if err := enforcer.GrantRole(tenantID, target.ID, role); err != nil {
		return nil, err
	}
	for _, p := range normalized {
		if err := enforcer.GrantPermission(tenantID, role, p.Object, p.Action); err != nil {
			return nil, err
		}
	}
	return &Result{
		TenantID: tenantID,
		UserID:   target.ID,
		Username: target.Username,
		Role:     role,
		Created:  created,
		Granted:  len(normalized),
	}, nil
}

// loadOrCreateUser 复用状态为 active 的同名用户；不存在时用输入密码创建。
func loadOrCreateUser(ctx context.Context, store UserStore, tenantID, username, password string) (*user.User, bool, error) {
	existing, err := store.FindByUsername(ctx, tenantID, username)
	switch {
	case err == nil:
		if existing == nil {
			return nil, false, errors.New("查询用户返回空结果")
		}
		if !existing.Active() {
			return nil, false, fmt.Errorf("已存在同名用户但状态为 %s，拒绝授予管理员角色", existing.Status)
		}
		return existing, false, nil
	case errors.Is(err, user.ErrNotFound):
		if utf8.RuneCountInString(password) < minPasswordRunes || len(password) > maxPasswordBytes {
			return nil, false, errors.New("新建用户时密码至少 8 个字符且不超过 1024 字节，请通过标准输入提供")
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			return nil, false, fmt.Errorf("生成密码哈希失败: %w", err)
		}
		created := &user.User{
			ID:           uuid.NewString(),
			TenantID:     tenantID,
			Username:     username,
			PasswordHash: hash,
			Status:       user.StatusActive,
		}
		if err := store.Create(ctx, created); err != nil {
			return nil, false, fmt.Errorf("创建首个管理员用户失败: %w", err)
		}
		return created, true, nil
	default:
		return nil, false, fmt.Errorf("查询用户失败: %w", err)
	}
}
