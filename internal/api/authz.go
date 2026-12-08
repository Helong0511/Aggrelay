package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
	"aggrelay/internal/httpx"
	"aggrelay/internal/user"
)

const maxAuthzBodyBytes = 4096

// AuthzManager 抽象授权变更，*authz.Enforcer 已实现。
type AuthzManager interface {
	GrantRole(tenantID, userID, role string) error
	RevokeRole(tenantID, userID, role string) error
	GrantPermission(tenantID, role, obj, act string) error
	RevokePermission(tenantID, role, obj, act string) error
}

// AuthzLister 抽象授权只读查询。
type AuthzLister interface {
	ListRoles(tenantID string) ([]authz.RoleBinding, error)
	ListPolicies(tenantID string) ([]authz.Policy, error)
}

// AuthzUserStore 抽象用户展示名查询。
type AuthzUserStore interface {
	FindByID(ctx context.Context, tenantID, id string) (*user.User, error)
}

// RoleCatalog 抽象角色定义查询。阶段 8 起角色可由租户自定义，
// 写入口必须查库确认角色已登记且启用，不能只依赖内置角色白名单。
// 未注入时退回内置角色白名单，保证精简档位与既有测试行为不变。
type RoleCatalog interface {
	RoleDefined(ctx context.Context, tenantID, name string) (bool, error)
}

// AuthzHandler 处理租户内的角色绑定与权限授予。租户只取令牌声明，
// 不接受客户端传入的租户参数。
type AuthzHandler struct {
	manager AuthzManager
	lister  AuthzLister
	users   AuthzUserStore
	roles   RoleCatalog
	audit   audit.Recorder
}

// NewAuthzHandler 构造授权管理处理器。recorder 为空时不写审计。
func NewAuthzHandler(manager AuthzManager, recorder audit.Recorder) (*AuthzHandler, error) {
	if manager == nil {
		return nil, errors.New("授权管理处理器依赖不能为空")
	}
	handler := &AuthzHandler{manager: manager, audit: recorder}
	if lister, ok := manager.(AuthzLister); ok {
		handler.lister = lister
	}
	return handler, nil
}

// WithUsers 注入用户查询，用于把角色绑定中的用户标识展示为用户名。
func (h *AuthzHandler) WithUsers(store AuthzUserStore) *AuthzHandler {
	h.users = store
	return h
}

// WithRoleCatalog 注入角色定义查询，使自定义角色可用于角色绑定与权限授予。
func (h *AuthzHandler) WithRoleCatalog(catalog RoleCatalog) *AuthzHandler {
	h.roles = catalog
	return h
}

// resolveRole 规范化角色名并按已登记的角色定义校验；未注入目录时回退内置白名单。
func (h *AuthzHandler) resolveRole(w http.ResponseWriter, r *http.Request,
	claims *auth.Claims, raw string) (string, bool) {
	role, ok := authz.NormalizeRole(raw)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色名格式不合法")
		return "", false
	}
	if h.roles == nil {
		if !authz.IsKnownRole(role) {
			writeError(w, http.StatusBadRequest, "invalid_request", "角色只能是超级管理员/管理员/财务/营运/操作员/代理/客户")
			return "", false
		}
		return role, true
	}
	defined, err := h.roles.RoleDefined(r.Context(), claims.TenantID, role)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("校验角色定义失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return "", false
	}
	if !defined {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色未在角色定义中登记或已停用")
		return "", false
	}
	return role, true
}

type roleBindingRequest struct {
	UserID string `json:"user_id"`
	Role   string `json:"role"`
}

type permissionRequest struct {
	Role   string `json:"role"`
	Object string `json:"object"`
	Action string `json:"action"`
}

// GrantRole 在当前租户内为用户绑定角色。
func (h *AuthzHandler) GrantRole(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	var req roleBindingRequest
	if !decodeAuthzBody(w, r, &req) {
		return
	}
	userID, ok := normalizeUserID(req.UserID)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "user_id 必须为 UUID")
		return
	}
	role, ok := h.resolveRole(w, r, claims, req.Role)
	if !ok {
		return
	}
	h.change(w, r, claims, audit.ActionRoleGrant, "user:"+userID+" role:"+role, func() error {
		return h.manager.GrantRole(claims.TenantID, userID, role)
	})
}

// RevokeRole 在当前租户内解除用户的角色绑定。
func (h *AuthzHandler) RevokeRole(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	var req roleBindingRequest
	if !decodeAuthzBody(w, r, &req) {
		return
	}
	userID, ok := normalizeUserID(req.UserID)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "user_id 必须为 UUID")
		return
	}
	role, ok := h.resolveRole(w, r, claims, req.Role)
	if !ok {
		return
	}
	h.change(w, r, claims, audit.ActionRoleRevoke, "user:"+userID+" role:"+role, func() error {
		return h.manager.RevokeRole(claims.TenantID, userID, role)
	})
}

// GrantPermission 在当前租户内为角色授予对象与动作。
func (h *AuthzHandler) GrantPermission(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	var req permissionRequest
	if !decodeAuthzBody(w, r, &req) {
		return
	}
	role, ok := h.resolveRole(w, r, claims, req.Role)
	if !ok {
		return
	}
	obj, act, ok := authz.NormalizePermission(req.Object, req.Action)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"object 必须以 / 开头且不超过 256 字节，action 不能为空且不超过 32 字节")
		return
	}
	h.change(w, r, claims, audit.ActionPermissionGrant, permissionReason(role, obj, act), func() error {
		return h.manager.GrantPermission(claims.TenantID, role, obj, act)
	})
}

// RevokePermission 在当前租户内撤销角色对某个对象与动作的授权。
func (h *AuthzHandler) RevokePermission(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	var req permissionRequest
	if !decodeAuthzBody(w, r, &req) {
		return
	}
	role, ok := h.resolveRole(w, r, claims, req.Role)
	if !ok {
		return
	}
	obj, act, ok := authz.NormalizePermission(req.Object, req.Action)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"object 必须以 / 开头且不超过 256 字节，action 不能为空且不超过 32 字节")
		return
	}
	h.change(w, r, claims, audit.ActionPermissionRevoke, permissionReason(role, obj, act), func() error {
		return h.manager.RevokePermission(claims.TenantID, role, obj, act)
	})
}

// ListRoles 返回当前租户的角色绑定，用户标识解析为可读用户名。
func (h *AuthzHandler) ListRoles(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	if h.lister == nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	bindings, err := h.lister.ListRoles(claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询角色绑定失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	names := make(map[string]string)
	items := make([]map[string]string, 0, len(bindings))
	for _, binding := range bindings {
		name := names[binding.UserID]
		if name == "" && h.users != nil {
			if u, err := h.users.FindByID(r.Context(), claims.TenantID, binding.UserID); err == nil {
				name = u.Username
				names[binding.UserID] = name
			}
		}
		items = append(items, map[string]string{
			"user_id":  binding.UserID,
			"username": name,
			"role":     binding.Role,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ListPermissions 返回当前租户的权限策略。
func (h *AuthzHandler) ListPermissions(w http.ResponseWriter, r *http.Request) {
	claims, ok := authzClaims(w, r)
	if !ok {
		return
	}
	if h.lister == nil {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
		return
	}
	policies, err := h.lister.ListPolicies(claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询权限策略失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]map[string]string, 0, len(policies))
	for _, policy := range policies {
		items = append(items, map[string]string{
			"role":   policy.Role,
			"object": policy.Object,
			"action": policy.Action,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// change 执行授权变更：成功返回 204，持久化失败返回 500，两种情况均写审计。
func (h *AuthzHandler) change(w http.ResponseWriter, r *http.Request, claims *auth.Claims,
	action, reason string, apply func() error) {
	if err := apply(); err != nil {
		logx.WithContext(r.Context()).Errorf("授权变更失败: action=%s err=%v", action, err)
		h.record(r, claims, action, audit.ResultFailure, "internal_error")
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	h.record(r, claims, action, audit.ResultSuccess, reason)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func validateRoleBinding(w http.ResponseWriter, req roleBindingRequest) (string, string, bool) {
	userID, ok := normalizeUserID(req.UserID)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "user_id 必须为 UUID")
		return "", "", false
	}
	role, ok := authz.NormalizeRole(req.Role)
	if !ok || !authz.IsKnownRole(role) {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色只能是超级管理员/管理员/财务/营运/操作员/代理/客户")
		return "", "", false
	}
	return userID, role, true
}

func validatePermission(w http.ResponseWriter, req permissionRequest) (string, string, string, bool) {
	role, ok := authz.NormalizeRole(req.Role)
	if !ok || !authz.IsKnownRole(role) {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色只能是超级管理员/管理员/财务/营运/操作员/代理/客户")
		return "", "", "", false
	}
	obj, act, ok := authz.NormalizePermission(req.Object, req.Action)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"object 必须以 / 开头且不超过 256 字节，action 不能为空且不超过 32 字节")
		return "", "", "", false
	}
	return role, obj, act, true
}

func permissionReason(role, obj, act string) string {
	return "role:" + role + " obj:" + obj + " act:" + act
}

func authzClaims(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, false
	}
	return claims, true
}

func decodeAuthzBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAuthzBodyBytes)
	if err := httpx.DecodeBody(w, r, maxAuthzBodyBytes, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return false
	}
	return true
}

func normalizeUserID(raw string) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

// record 同步写审计；失败只记运行日志，不影响授权变更结果。
func (h *AuthzHandler) record(r *http.Request, claims *auth.Claims, action, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    action,
		Resource:  audit.ResourceAuthz,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入审计日志失败: %v", err)
	}
}
