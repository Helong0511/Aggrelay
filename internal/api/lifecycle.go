// Package api 提供用户生命周期 HTTP 处理器。
package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/userlife"
)

const maxLifecycleBodyBytes = 8192

// LifecycleStore 抽象生命周期状态查询、流水查询与状态迁移。
type LifecycleStore interface {
	Get(ctx context.Context, tenantID, userID string) (*userlife.Account, error)
	ListLogs(ctx context.Context, tenantID, userID string, limit int) ([]userlife.StatusLog, error)
	Transition(ctx context.Context, input userlife.TransitionInput) (*userlife.Account, error)
}

// RoleChecker 提供操作人的角色绑定；*authz.Enforcer 已实现。
type RoleChecker interface {
	RolesForUser(tenantID, userID string) ([]string, error)
}

// LifecycleHandler 处理用户生命周期查询与受控迁移。
type LifecycleHandler struct {
	store LifecycleStore
	roles RoleChecker
}

// NewLifecycleHandler 构造生命周期处理器。
func NewLifecycleHandler(store LifecycleStore, roles RoleChecker) (*LifecycleHandler, error) {
	if store == nil || roles == nil {
		return nil, errors.New("用户生命周期处理器依赖不能为空")
	}
	return &LifecycleHandler{store: store, roles: roles}, nil
}

// GetLifecycle GET /api/v1/users/:id/lifecycle。
func (h *LifecycleHandler) GetLifecycle(w http.ResponseWriter, r *http.Request) {
	claims, userID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	account, err := h.store.Get(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeLifecycleError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, account)
}

// ListLifecycleLogs GET /api/v1/users/:id/lifecycle/logs。
func (h *LifecycleHandler) ListLifecycleLogs(w http.ResponseWriter, r *http.Request) {
	claims, userID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须为 1..200")
			return
		}
		limit = parsed
	}
	items, err := h.store.ListLogs(r.Context(), claims.TenantID, userID, limit)
	if err != nil {
		writeLifecycleError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "limit": limit})
}

// Freeze 冻结账户。
func (h *LifecycleHandler) Freeze(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationFreeze)
}

// Unfreeze 解除冻结。
func (h *LifecycleHandler) Unfreeze(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationUnfreeze)
}

// Disable 禁用账户。
func (h *LifecycleHandler) Disable(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationDisable)
}

// Restore 恢复禁用或管理员锁定的账户。
func (h *LifecycleHandler) Restore(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationRestore)
}

// Lock 管理员锁定账户。
func (h *LifecycleHandler) Lock(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationLock)
}

// CloseRequest 提交注销申请。
func (h *LifecycleHandler) CloseRequest(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationCloseRequest)
}

// CloseCancel 取消注销申请。
func (h *LifecycleHandler) CloseCancel(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationCloseCancel)
}

// CloseConfirm 确认完成注销。
func (h *LifecycleHandler) CloseConfirm(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationCloseConfirm)
}

// RestoreClosed 受控恢复已注销账户。
func (h *LifecycleHandler) RestoreClosed(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, userlife.OperationRestoreClosed)
}

type lifecycleRequest struct {
	Reason  string     `json:"reason"`
	Remark  string     `json:"remark"`
	Until   *time.Time `json:"until"`
	Confirm bool       `json:"confirm"`
}

func (h *LifecycleHandler) transition(w http.ResponseWriter, r *http.Request, operation string) {
	claims, userID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	var req lifecycleRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxLifecycleBodyBytes)
	if err := httpx.DecodeBody(w, r, maxLifecycleBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}
	roles, err := h.roles.RolesForUser(claims.TenantID, claims.UserID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取生命周期操作人角色失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	account, err := h.store.Transition(r.Context(), userlife.TransitionInput{
		TenantID:         claims.TenantID,
		UserID:           userID,
		Operation:        operation,
		Reason:           req.Reason,
		Remark:           req.Remark,
		Until:            req.Until,
		Confirm:          req.Confirm,
		ActorUserID:      claims.UserID,
		OperatorID:       claims.UserID,
		OperatorUsername: claims.Username,
		ClientIP:         auditIP(r),
		RequestID:        httpx.RequestIDFromContext(r.Context()),
		ActorIsAdmin:     hasRole(roles, "admin"),
		ActorRoles:       roles,
	})
	if err != nil {
		writeLifecycleError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, account)
}

func lifecycleRequestIdentity(w http.ResponseWriter, r *http.Request) (*auth.Claims, string, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, "", false
	}
	userID, ok := parsePathUUID(w, r, "id")
	if !ok {
		return nil, "", false
	}
	return claims, userID, true
}

func hasRole(roles []string, target string) bool {
	for _, role := range roles {
		if role == target {
			return true
		}
	}
	return false
}

func writeLifecycleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, userlife.ErrConfirmationRequired):
		writeError(w, http.StatusBadRequest, "confirmation_required", "请明确确认本次状态变更")
	case errors.Is(err, userlife.ErrReasonRequired):
		writeError(w, http.StatusBadRequest, "reason_required", "状态变更原因至少需要 4 个字符")
	case errors.Is(err, userlife.ErrInvalidTransition):
		writeError(w, http.StatusBadRequest, "invalid_transition", "当前账户状态不允许执行此操作")
	case errors.Is(err, userlife.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid_request", "用户生命周期参数不合法")
	case errors.Is(err, userlife.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
	case errors.Is(err, userlife.ErrTargetAdmin):
		writeError(w, http.StatusForbidden, "target_admin_forbidden", "非超级管理员不得收紧管理员账户")
	case errors.Is(err, userlife.ErrSelfLockout):
		writeError(w, http.StatusForbidden, "self_lockout_forbidden", "禁止操作自己进入不可登录状态")
	case errors.Is(err, userlife.ErrLastAdmin):
		writeError(w, http.StatusForbidden, "last_admin_required", "必须保留至少一名有效超级管理员")
	case errors.Is(err, userlife.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "无权执行该用户生命周期操作")
	case errors.Is(err, userlife.ErrCloseBlocked):
		var blocked *userlife.CloseBlockedError
		if errors.As(err, &blocked) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"code": "close_blocked", "message": "账户注销被前置条件阻断",
				"blockers": blocked.Blockers,
			})
			return
		}
		writeError(w, http.StatusConflict, "close_blocked", "账户注销被前置条件阻断")
	default:
		logx.Errorf("用户生命周期操作失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}
