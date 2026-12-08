package api

import (
	"net/http"

	"aggrelay/internal/modules/builtin"
	"aggrelay/internal/profile"
)

// PlatformModulesHandler 暴露当前进程已编译模块与运行时启用状态。
// 只读接口；模块授权与生产版本管理在后续 Sprint 扩展。
type PlatformModulesHandler struct {
	features profile.Features
}

// NewPlatformModulesHandler 构造模块清单 Handler。
func NewPlatformModulesHandler(features profile.Features) *PlatformModulesHandler {
	return &PlatformModulesHandler{features: features}
}

// List 返回内置模块状态。
func (h *PlatformModulesHandler) List(w http.ResponseWriter, r *http.Request) {
	list, err := builtin.StatusList(h.features)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "module_status_failed", "模块状态读取失败")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"items": list,
		"total": len(list),
	})
}
