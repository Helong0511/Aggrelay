package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/user"
)

// LoginLockStore 抽象临时登录锁定的查看与解除。
type LoginLockStore interface {
	ListLoginLocks(ctx context.Context, tenantID string) ([]user.LoginLock, error)
	ClearLoginLock(ctx context.Context, tenantID, userID string) (string, error)
	ListIPLoginLocks(ctx context.Context, tenantID string) ([]user.IPLoginLock, error)
	ClearIPLoginLock(ctx context.Context, tenantID, ip string) (string, error)
}

// LoginLockHandler 供超级管理员查看并解除临时登录锁定。
type LoginLockHandler struct {
	store LoginLockStore
	roles RoleChecker
	audit audit.Recorder
}

// NewLoginLockHandler 构造临时登录锁定处理器。
func NewLoginLockHandler(store LoginLockStore, roles RoleChecker, recorder audit.Recorder) (*LoginLockHandler, error) {
	if store == nil || roles == nil {
		return nil, errors.New("临时登录锁定处理器依赖不能为空")
	}
	return &LoginLockHandler{store: store, roles: roles, audit: recorder}, nil
}

type loginLockView struct {
	ID                  string `json:"id"`
	Username            string `json:"username"`
	Status              string `json:"status"`
	FailedLoginAttempts int    `json:"failed_login_attempts"`
	LockedUntil         string `json:"locked_until"`
}

func (h *LoginLockHandler) requireSuperAdmin(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, false
	}
	roles, err := h.roles.RolesForUser(claims.TenantID, claims.UserID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取操作人角色失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return nil, false
	}
	for _, role := range roles {
		if role == "admin" {
			return claims, true
		}
	}
	writeError(w, http.StatusForbidden, "forbidden", "仅超级管理员可以查看或解除临时登录锁定")
	return nil, false
}

// List GET /api/v1/users/login-locks。
func (h *LoginLockHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireSuperAdmin(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListLoginLocks(r.Context(), claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询临时登录锁定失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	views := make([]loginLockView, 0, len(items))
	for _, item := range items {
		views = append(views, loginLockView{
			ID:                  item.ID,
			Username:            item.Username,
			Status:              item.Status,
			FailedLoginAttempts: item.FailedLoginAttempts,
			LockedUntil:         item.LockedUntil.UTC().Format(time.RFC3339),
		})
	}
	ipItems, err := h.store.ListIPLoginLocks(r.Context(), claims.TenantID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询来源登录锁定失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	ips := make([]map[string]any, 0, len(ipItems))
	for _, item := range ipItems {
		ips = append(ips, map[string]any{
			"ip":                    item.IP,
			"failed_login_attempts": item.FailedLoginAttempts,
			"locked_until":          item.LockedUntil.UTC().Format(time.RFC3339),
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": views, "ips": ips})
}

type loginIPUnlockRequest struct {
	IP string `json:"ip"`
}

// UnlockIP POST /api/v1/users/login-ip-unlock。
func (h *LoginLockHandler) UnlockIP(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireSuperAdmin(w, r)
	if !ok {
		return
	}
	var req loginIPUnlockRequest
	if err := decodeLoginIPUnlock(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "来源地址不合法")
		return
	}
	ip, err := h.store.ClearIPLoginLock(r.Context(), claims.TenantID, req.IP)
	if errors.Is(err, user.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "来源锁定不存在")
		return
	}
	if errors.Is(err, user.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "来源地址不合法")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("解除来源登录锁定失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	h.recordUnlock(r, claims, "解除来源 "+ip+" 的临时登录锁定")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"ip":           ip,
		"login_locked": false,
		"locked_until": nil,
	})
}

// Unlock POST /api/v1/users/:id/login-unlock。
func (h *LoginLockHandler) Unlock(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.requireSuperAdmin(w, r)
	if !ok {
		return
	}
	userID, ok := parsePathUUID(w, r, "id")
	if !ok {
		return
	}
	username, err := h.store.ClearLoginLock(r.Context(), claims.TenantID, userID)
	if errors.Is(err, user.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("解除临时登录锁定失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	h.recordUnlock(r, claims, "解除用户 "+username+" 的临时登录锁定")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"id":           userID,
		"username":     username,
		"login_locked": false,
		"locked_until": nil,
	})
}

func decodeLoginIPUnlock(r *http.Request, dst *loginIPUnlockRequest) error {
	if r.Body == nil {
		return errors.New("empty")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1024))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return err
	}
	dst.IP = strings.TrimSpace(dst.IP)
	if net.ParseIP(dst.IP) == nil {
		return errors.New("invalid ip")
	}
	return nil
}

func (h *LoginLockHandler) recordUnlock(r *http.Request, claims *auth.Claims, reason string) {
	if h.audit == nil || claims == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Username:  claims.Username,
		Action:    audit.ActionLoginUnlock,
		Resource:  audit.ResourceUser,
		Result:    audit.ResultSuccess,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入解除登录锁定审计失败: %v", err)
	}
}
