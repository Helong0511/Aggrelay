package api

import (
	"errors"
	"net/http"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/auth"
	"aggrelay/internal/sysconfig"
)

// SystemSettingsHandler 处理系统设置。
type SystemSettingsHandler struct {
	store *sysconfig.Store
}

// NewSystemSettingsHandler 构造。
func NewSystemSettingsHandler(store *sysconfig.Store) (*SystemSettingsHandler, error) {
	if store == nil {
		return nil, errors.New("系统设置存储不能为空")
	}
	return &SystemSettingsHandler{store: store}, nil
}

// List GET /api/v1/system/settings
func (h *SystemSettingsHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	items, err := h.store.List(r.Context(), claims.TenantID, false)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("列出系统设置失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if items == nil {
		items = []sysconfig.Setting{}
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Upsert PUT /api/v1/system/settings
func (h *SystemSettingsHandler) Upsert(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	var req sysconfig.UpsertInput
	if !decodeAdminBody(w, r, &req) {
		return
	}
	item, err := h.store.Upsert(r.Context(), claims.TenantID, claims.UserID, req)
	if errors.Is(err, sysconfig.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "配置键或值不合法，且禁止写入密钥类配置")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("保存系统设置失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, item)
}
