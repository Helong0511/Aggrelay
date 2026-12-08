package api

import (
	"net/http"

	"aggrelay/internal/modules/builtin"
	"aggrelay/internal/platform/module"
	"aggrelay/internal/profile"
)

// PlatformModulesHandler 暴露当前进程已编译模块与运行时启用状态。
// 只读接口；模块授权与生产版本管理在后续 Sprint 扩展。
type PlatformModulesHandler struct {
	features profile.Features
	gate     *module.Gate
}

// NewPlatformModulesHandler 构造模块清单 Handler。
func NewPlatformModulesHandler(features profile.Features) *PlatformModulesHandler {
	return &PlatformModulesHandler{features: features}
}

// WithGate 附加路由门控视图（可选）。
func (h *PlatformModulesHandler) WithGate(gate *module.Gate) *PlatformModulesHandler {
	h.gate = gate
	return h
}

// List 返回内置模块状态，并附带启用模块的权限/菜单/任务贡献与路由绑定。
func (h *PlatformModulesHandler) List(w http.ResponseWriter, r *http.Request) {
	list, err := builtin.StatusList(h.features)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "module_status_failed", "模块状态读取失败")
		return
	}
	contrib, err := builtin.CollectContributions(h.features)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "module_status_failed", "模块贡献读取失败")
		return
	}
	payload := map[string]any{
		"items":           list,
		"total":           len(list),
		"contributions":   contrib,
		"route_bindings":  builtin.RouteBindings(),
	}
	if h.gate != nil {
		payload["route_bindings"] = h.gate.Bindings()
	}
	noStore(w)
	writeJSON(w, http.StatusOK, payload)
}
