// Package api 提供全部 HTTP 业务处理器，包括认证、用户生命周期、用户与角色设置、
// 文件与任务、开放 API 及平台化模块入口。
//
// 安全边界：
//   - 所有路由都由 app.go 的 permitted(object, action) 强制鉴权，handler 内不再自行判权；
//   - 租户标识只取 JWT 声明，路径参数只有用户 / 角色 / 功能点标识，不接受客户端租户；
//   - 角色与权限点写入前分别对照 roles 与 permission_catalog，杜绝幽灵角色 / 幽灵策略；
//   - 所有设置变更在数据库事务内写入 audit_logs 的 before/after 快照，绝不记录密码明文或哈希。
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/rbac"
)

const maxAdminBodyBytes = 16384

// AdminStore 抽象设置存储，*rbac.Store 已实现。
type AdminStore interface {
	ListRoles(ctx context.Context, tenantID string) ([]rbac.Role, error)
	RoleDefined(ctx context.Context, tenantID, name string) (bool, error)
	CreateRole(ctx context.Context, tenantID string, in rbac.RoleInput, ch rbac.Change) (*rbac.Role, error)
	UpdateRole(ctx context.Context, tenantID, name string, in rbac.RoleInput, ch rbac.Change) (*rbac.Role, error)
	DeleteRole(ctx context.Context, tenantID, name string, ch rbac.Change) error
	ListPermissionCatalog(ctx context.Context) ([]rbac.PermissionPoint, error)
	UpdatePermissionPoint(ctx context.Context, id int64, in rbac.PermissionInput, ch rbac.Change) (*rbac.PermissionPoint, error)
	GetUser(ctx context.Context, tenantID, userID string) (*rbac.UserSettings, error)
	UpdateUser(ctx context.Context, tenantID, userID string, in rbac.UserInput, ch rbac.Change) (*rbac.UserSettings, error)
	UpdateUserWithRoles(ctx context.Context, tenantID, userID string, in rbac.UserInput, roles []string, ch rbac.Change) (*rbac.UserSettings, error)
	SetPassword(ctx context.Context, tenantID, userID, passwordHash string, ch rbac.Change) error
	SetUserRoles(ctx context.Context, tenantID, userID string, roles []string, ch rbac.Change) error
	SetRolePermissions(ctx context.Context, tenantID, role string, policies []rbac.PolicyInput, ch rbac.Change) error
	ListAudit(ctx context.Context, tenantID string, q rbac.AuditQuery) ([]rbac.AuditEntry, bool, error)
}

// PolicyReloader 抽象授权策略重载，*authz.Enforcer 已实现。
type PolicyReloader interface{ Reload(context.Context) error }

// AdminHandler 处理租户内的用户、角色与功能点设置。
type AdminHandler struct {
	store  AdminStore
	reload PolicyReloader
}

// NewAdminHandler 构造设置处理器；reload 可为空（纯内存授权器或测试）。
func NewAdminHandler(store AdminStore, reload PolicyReloader) (*AdminHandler, error) {
	if store == nil {
		return nil, errors.New("设置处理器依赖不能为空")
	}
	return &AdminHandler{store: store, reload: reload}, nil
}

func (h *AdminHandler) claims(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, false
	}
	return claims, true
}

func decodeAdminBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	if err := httpx.DecodeBody(w, r, maxAdminBodyBytes, dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return false
	}
	return true
}

// change 构造与业务变更同事务写入的审计事件。
func (h *AdminHandler) change(r *http.Request, claims *auth.Claims,
	action, resource, reason, targetType, targetID string) rbac.Change {
	return rbac.Change{
		ActorTenant:   claims.TenantID,
		ActorID:       claims.UserID,
		ActorUsername: claims.Username,
		Action:        action,
		Resource:      resource,
		Reason:        reason,
		RequestID:     httpx.RequestIDFromContext(r.Context()),
		TargetType:    targetType,
		TargetID:      targetID,
	}
}

// reloadPolicies 让当前实例的内存模型与事务提交后的数据库事实源对齐。
// 重载失败只记日志：数据库变更已提交，返回 5xx 会让客户端误以为失败并重复提交。
func (h *AdminHandler) reloadPolicies(r *http.Request) {
	if h.reload == nil {
		return
	}
	if err := h.reload.Reload(r.Context()); err != nil {
		logx.WithContext(r.Context()).Errorf("重新加载授权策略失败，其他实例需重启后生效: %v", err)
	}
}

func writeAdminError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rbac.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin_required", "必须保留至少一名有效超级管理员")
	case errors.Is(err, rbac.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid_request", "设置参数不合法")
	case errors.Is(err, rbac.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "目标不存在")
	case errors.Is(err, rbac.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "名称已存在")
	case errors.Is(err, rbac.ErrProtectedRole):
		writeError(w, http.StatusForbidden, "forbidden", "内置角色不可删除")
	case errors.Is(err, rbac.ErrRoleInUse):
		writeError(w, http.StatusConflict, "role_in_use", "角色仍被引用，请先解除绑定或清空权限")
	default:
		logx.Errorf("设置变更失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// ---------------------------------------------------------------------------
// 角色定义
// ---------------------------------------------------------------------------

// ListRoles GET /api/v1/roles
func (h *AdminHandler) ListRoles(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListRoles(r.Context(), claims.TenantID)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// CreateRole POST /api/v1/roles
func (h *AdminHandler) CreateRole(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	var in rbac.RoleInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	ch := h.change(r, claims, "admin.role.create", "role", "created_role:"+in.Name, "role", in.Name)
	role, err := h.store.CreateRole(r.Context(), claims.TenantID, in, ch)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, role)
}

// UpdateRole PUT /api/v1/roles/:name
func (h *AdminHandler) UpdateRole(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	name := strings.ToLower(strings.TrimSpace(pathvar.Vars(r)["name"]))
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色名不能为空")
		return
	}
	var in rbac.RoleInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	ch := h.change(r, claims, "admin.role.update", "role", "updated_role:"+name, "role", name)
	role, err := h.store.UpdateRole(r.Context(), claims.TenantID, name, in, ch)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, role)
}

// DeleteRole DELETE /api/v1/roles/:name
func (h *AdminHandler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	name := strings.ToLower(strings.TrimSpace(pathvar.Vars(r)["name"]))
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色名不能为空")
		return
	}
	ch := h.change(r, claims, "admin.role.delete", "role", "deleted_role:"+name, "role", name)
	if err := h.store.DeleteRole(r.Context(), claims.TenantID, name, ch); err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// 功能点清单
// ---------------------------------------------------------------------------

// ListPermissionCatalog GET /api/v1/permission-catalog
func (h *AdminHandler) ListPermissionCatalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.claims(w, r); !ok {
		return
	}
	items, err := h.store.ListPermissionCatalog(r.Context())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// UpdatePermissionPoint PUT /api/v1/permission-catalog/:id
func (h *AdminHandler) UpdatePermissionPoint(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(pathvar.Vars(r)["id"]), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "功能点标识不合法")
		return
	}
	var in rbac.PermissionInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	ch := h.change(r, claims, "admin.permission.update", "permission",
		"updated_permission:"+strconv.FormatInt(id, 10), "permission", strconv.FormatInt(id, 10))
	point, err := h.store.UpdatePermissionPoint(r.Context(), id, in, ch)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, point)
}

// ---------------------------------------------------------------------------
// 用户详细设置
// ---------------------------------------------------------------------------

// GetUser GET /api/v1/users/:id
func (h *AdminHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseAdminUUID(w, pathvar.Vars(r)["id"])
	if !ok {
		return
	}
	u, err := h.store.GetUser(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, u)
}

// UpdateUser PUT /api/v1/users/:id
func (h *AdminHandler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseAdminUUID(w, pathvar.Vars(r)["id"])
	if !ok {
		return
	}
	var req struct {
		rbac.UserInput
		Roles *[]string `json:"roles"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	current, err := h.store.GetUser(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	if req.Status != "" && req.Status != current.Status {
		writeError(w, http.StatusBadRequest, "status_via_lifecycle_only",
			"用户状态只能通过生命周期接口变更")
		return
	}
	// 兼容未携带 status 的资料更新，同时确保底层设置存储不会改写生命周期状态。
	req.Status = current.Status
	// 禁止把自己停用或锁定，避免管理员误操作导致租户失去唯一管理入口。
	if userID == claims.UserID && req.Status != "active" {
		writeError(w, http.StatusBadRequest, "invalid_request", "不能停用或锁定当前登录账号")
		return
	}
	ch := h.change(r, claims, "admin.user.update", "user", "updated_user:"+userID, "user", userID)
	var u *rbac.UserSettings
	if req.Roles == nil {
		u, err = h.store.UpdateUser(r.Context(), claims.TenantID, userID, req.UserInput, ch)
	} else {
		roles, ok := h.normalizeRoles(w, r, claims.TenantID, *req.Roles)
		if !ok {
			return
		}
		u, err = h.store.UpdateUserWithRoles(r.Context(), claims.TenantID, userID, req.UserInput, roles, ch)
	}
	if err != nil {
		writeAdminError(w, err)
		return
	}
	if req.Roles != nil {
		h.reloadPolicies(r)
	}
	noStore(w)
	writeJSON(w, http.StatusOK, u)
}

// ResetPassword POST /api/v1/users/:id/password
func (h *AdminHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseAdminUUID(w, pathvar.Vars(r)["id"])
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	if utf8.RuneCountInString(req.Password) < minPasswordRunes || len(req.Password) > maxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request", "密码至少 8 个字符且不超过 1024 字节")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	ch := h.change(r, claims, "admin.user.password", "user", "password_reset:"+userID, "user", userID)
	if err := h.store.SetPassword(r.Context(), claims.TenantID, userID, hash, ch); err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// SetUserRoles PUT /api/v1/users/:id/roles —— 事务化批量替换用户角色。
func (h *AdminHandler) SetUserRoles(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseAdminUUID(w, pathvar.Vars(r)["id"])
	if !ok {
		return
	}
	var req struct {
		Roles []string `json:"roles"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	if len(req.Roles) > 32 {
		writeError(w, http.StatusBadRequest, "invalid_request", "单次最多设置 32 个角色")
		return
	}
	roles, ok := h.normalizeRoles(w, r, claims.TenantID, req.Roles)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.roles", "user", "set_roles:"+userID, "user", userID)
	if err := h.store.SetUserRoles(r.Context(), claims.TenantID, userID, roles, ch); err != nil {
		writeAdminError(w, err)
		return
	}
	h.reloadPolicies(r)
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"user_id": userID, "roles": roles})
}

func (h *AdminHandler) normalizeRoles(w http.ResponseWriter, r *http.Request,
	tenantID string, input []string) ([]string, bool) {
	if len(input) > 32 {
		writeError(w, http.StatusBadRequest, "invalid_request", "单次最多设置 32 个角色")
		return nil, false
	}
	seen := map[string]struct{}{}
	roles := make([]string, 0, len(input))
	for _, raw := range input {
		role := strings.ToLower(strings.TrimSpace(raw))
		if role == "" {
			continue
		}
		if _, dup := seen[role]; dup {
			continue
		}
		defined, err := h.store.RoleDefined(r.Context(), tenantID, role)
		if err != nil {
			writeAdminError(w, err)
			return nil, false
		}
		if !defined {
			writeError(w, http.StatusBadRequest, "invalid_request", "角色未在角色定义中登记或已停用")
			return nil, false
		}
		seen[role] = struct{}{}
		roles = append(roles, role)
	}
	return roles, true
}

// SetRolePermissions PUT /api/v1/roles/:name/permissions —— 事务化批量替换角色权限。
func (h *AdminHandler) SetRolePermissions(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	role := strings.ToLower(strings.TrimSpace(pathvar.Vars(r)["name"]))
	if role == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "角色名不能为空")
		return
	}
	var req struct {
		Policies []rbac.PolicyInput `json:"policies"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	catalog, err := h.store.ListPermissionCatalog(r.Context())
	if err != nil {
		writeAdminError(w, err)
		return
	}
	known := make(map[string]struct{}, len(catalog))
	for _, point := range catalog {
		known[point.Object+"|"+point.Action] = struct{}{}
	}
	seen := map[string]struct{}{}
	policies := make([]rbac.PolicyInput, 0, len(req.Policies))
	for _, p := range req.Policies {
		key := p.Object + "|" + p.Action
		if _, ok := known[key]; !ok {
			writeError(w, http.StatusBadRequest, "invalid_request", "权限点未在功能清单中登记，拒绝写入幽灵策略")
			return
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		policies = append(policies, p)
	}
	ch := h.change(r, claims, "admin.role.permissions", "role", "set_permissions:"+role, "role", role)
	if err := h.store.SetRolePermissions(r.Context(), claims.TenantID, role, policies, ch); err != nil {
		writeAdminError(w, err)
		return
	}
	h.reloadPolicies(r)
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"role": role, "policies": policies})
}

// ---------------------------------------------------------------------------
// 审计与设置变更留痕
// ---------------------------------------------------------------------------

// ListAudit GET /api/v1/audit-logs
func (h *AdminHandler) ListAudit(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须为 1..200")
			return
		}
		limit = parsed
	}
	filter := rbac.AuditQuery{
		Limit:      limit,
		Action:     strings.TrimSpace(q.Get("action")),
		TargetType: strings.TrimSpace(q.Get("target_type")),
		TargetID:   strings.TrimSpace(q.Get("target_id")),
		ActorID:    strings.TrimSpace(q.Get("actor_id")),
	}
	if filter.ActorID != "" {
		if _, err := uuid.Parse(filter.ActorID); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "actor_id 必须为 UUID")
			return
		}
	}
	items, hasMore, err := h.store.ListAudit(r.Context(), claims.TenantID, filter)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "limit": limit, "has_more": hasMore,
	})
}

func parseAdminUUID(w http.ResponseWriter, raw string) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "标识必须为 UUID")
		return "", false
	}
	return parsed.String(), true
}
