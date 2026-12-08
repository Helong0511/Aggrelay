package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/scheduler"
)

// SchedulerHandler 管理定时任务。
type SchedulerHandler struct {
	store *scheduler.Store
	reg   *scheduler.Registry
}

// NewSchedulerHandler 构造。
func NewSchedulerHandler(store *scheduler.Store, reg *scheduler.Registry) (*SchedulerHandler, error) {
	if store == nil || reg == nil {
		return nil, errors.New("定时任务依赖不能为空")
	}
	return &SchedulerHandler{store: store, reg: reg}, nil
}

// List GET /api/v1/scheduler/jobs
func (h *SchedulerHandler) List(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	items, err := h.store.ListJobs(r.Context())
	if err != nil {
		logx.WithContext(r.Context()).Errorf("列出定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if items == nil {
		items = []scheduler.Job{}
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Update PUT /api/v1/scheduler/jobs/:job_key
func (h *SchedulerHandler) Update(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	var req struct {
		Enabled  *bool  `json:"enabled"`
		CronExpr string `json:"cron_expr"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	var (
		job *scheduler.Job
		err error
	)
	if req.CronExpr != "" {
		job, err = h.store.UpdateCron(r.Context(), jobKey, req.CronExpr)
	}
	if err == nil && req.Enabled != nil {
		job, err = h.store.SetEnabled(r.Context(), jobKey, *req.Enabled)
	}
	if errors.Is(err, scheduler.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
		return
	}
	if errors.Is(err, scheduler.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "定时任务参数不合法")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("更新定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if job == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "未提供可更新字段")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, job)
}

// ListRuns GET /api/v1/scheduler/jobs/:job_key/runs
func (h *SchedulerHandler) ListRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	job, err := h.store.GetByKey(r.Context(), jobKey)
	if errors.Is(err, scheduler.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	runs, err := h.store.ListRuns(r.Context(), job.ID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if runs == nil {
		runs = []scheduler.Run{}
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

// Trigger POST /api/v1/scheduler/jobs/:job_key/run —— 手动触发一次（仍走 Handler 白名单）。
func (h *SchedulerHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	node, _ := os.Hostname()
	run, err := scheduler.RunOnce(r.Context(), h.store, h.reg, jobKey, node)
	switch {
	case errors.Is(err, scheduler.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
	case errors.Is(err, scheduler.ErrJobDisabled):
		writeError(w, http.StatusConflict, "job_disabled", "定时任务已停用")
	case errors.Is(err, scheduler.ErrUnknownHandler):
		writeError(w, http.StatusBadRequest, "unknown_handler", "未注册的任务处理器")
	case err != nil:
		logx.WithContext(r.Context()).Errorf("触发定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	default:
		noStore(w)
		writeJSON(w, http.StatusOK, run)
	}
}
