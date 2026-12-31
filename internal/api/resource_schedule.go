package api

import (
	"errors"
	"net/http"
	"strconv"

	"aggrelay/internal/auth"
	"aggrelay/internal/resload"
)

// ResourceScheduleHandler 提供资源动态调度的实时状态与历史记录。
type ResourceScheduleHandler struct {
	engine *resload.Engine
}

// NewResourceScheduleHandler 构造资源调度状态查询处理器。
func NewResourceScheduleHandler(engine *resload.Engine) (*ResourceScheduleHandler, error) {
	if engine == nil {
		return nil, errors.New("资源调度器不能为空")
	}
	return &ResourceScheduleHandler{engine: engine}, nil
}

// Status GET /api/v1/system/resource-schedule
func (h *ResourceScheduleHandler) Status(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, h.engine.Status())
}

// Logs GET /api/v1/system/resource-schedule/logs
func (h *ResourceScheduleHandler) Logs(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit 必须为 1..100 的整数")
			return
		}
		limit = n
	}
	items := h.engine.Logs(r.Context(), limit)
	if items == nil {
		items = []resload.Record{}
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
