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

// ListHandlers GET /api/v1/scheduler/handlers —— 返回进程内白名单处理器，供创建/编辑下拉。
func (h *SchedulerHandler) ListHandlers(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	keys := h.reg.Keys()
	items := make([]map[string]string, 0, len(keys))
	for _, k := range keys {
		items = append(items, map[string]string{"handler_key": k})
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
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

// Get GET /api/v1/scheduler/jobs/:job_key
func (h *SchedulerHandler) Get(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	job, err := h.store.GetByKey(r.Context(), jobKey)
	if errors.Is(err, scheduler.ErrNotFound) || errors.Is(err, scheduler.ErrInvalidArgument) {
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, job)
}

type schedulerJobBody struct {
	JobKey         string `json:"job_key"`
	Name           string `json:"name"`
	CronExpr       string `json:"cron_expr"`
	HandlerKey     string `json:"handler_key"`
	Enabled        *bool  `json:"enabled"`
	TimeoutSeconds *int   `json:"timeout_seconds"`
	MaxRetries     *int   `json:"max_retries"`
	Description    string `json:"description"`
	ModuleCode     string `json:"module_code"`
}

// Create POST /api/v1/scheduler/jobs
func (h *SchedulerHandler) Create(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	var req schedulerJobBody
	if !decodeAdminBody(w, r, &req) {
		return
	}
	handlerKey := strings.TrimSpace(req.HandlerKey)
	if !h.reg.Has(handlerKey) {
		writeError(w, http.StatusBadRequest, "unknown_handler", "未注册的任务处理器，禁止绑定未审核 Handler")
		return
	}
	in := scheduler.CreateInput{
		JobKey:      req.JobKey,
		Name:        req.Name,
		CronExpr:    req.CronExpr,
		HandlerKey:  handlerKey,
		Enabled:     req.Enabled,
		Description: req.Description,
		ModuleCode:  req.ModuleCode,
	}
	if req.TimeoutSeconds != nil {
		in.TimeoutSeconds = *req.TimeoutSeconds
	}
	if req.MaxRetries != nil {
		in.MaxRetries = *req.MaxRetries
	}
	job, err := h.store.Create(r.Context(), in)
	switch {
	case errors.Is(err, scheduler.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid_request", "定时任务参数不合法")
	case errors.Is(err, scheduler.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "任务标识已存在")
	case err != nil:
		logx.WithContext(r.Context()).Errorf("创建定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	default:
		noStore(w)
		writeJSON(w, http.StatusCreated, job)
	}
}

// Update PUT /api/v1/scheduler/jobs/:job_key
func (h *SchedulerHandler) Update(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	var req struct {
		Name           *string `json:"name"`
		CronExpr       *string `json:"cron_expr"`
		HandlerKey     *string `json:"handler_key"`
		Enabled        *bool   `json:"enabled"`
		TimeoutSeconds *int    `json:"timeout_seconds"`
		MaxRetries     *int    `json:"max_retries"`
		Description    *string `json:"description"`
	}
	if !decodeAdminBody(w, r, &req) {
		return
	}
	if req.Name == nil && req.CronExpr == nil && req.HandlerKey == nil &&
		req.Enabled == nil && req.TimeoutSeconds == nil && req.MaxRetries == nil && req.Description == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "未提供可更新字段")
		return
	}
	if req.HandlerKey != nil {
		handlerKey := strings.TrimSpace(*req.HandlerKey)
		if !h.reg.Has(handlerKey) {
			writeError(w, http.StatusBadRequest, "unknown_handler", "未注册的任务处理器，禁止绑定未审核 Handler")
			return
		}
		req.HandlerKey = &handlerKey
	}
	job, err := h.store.UpdateJob(r.Context(), jobKey, scheduler.UpdateInput{
		Name:           req.Name,
		CronExpr:       req.CronExpr,
		HandlerKey:     req.HandlerKey,
		Enabled:        req.Enabled,
		TimeoutSeconds: req.TimeoutSeconds,
		MaxRetries:     req.MaxRetries,
		Description:    req.Description,
	})
	switch {
	case errors.Is(err, scheduler.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
	case errors.Is(err, scheduler.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid_request", "定时任务参数不合法")
	case err != nil:
		logx.WithContext(r.Context()).Errorf("更新定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	default:
		noStore(w)
		writeJSON(w, http.StatusOK, job)
	}
}

// Delete DELETE /api/v1/scheduler/jobs/:job_key
func (h *SchedulerHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.ClaimsFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	jobKey := strings.TrimSpace(pathvar.Vars(r)["job_key"])
	err := h.store.Delete(r.Context(), jobKey)
	switch {
	case errors.Is(err, scheduler.ErrNotFound), errors.Is(err, scheduler.ErrInvalidArgument):
		writeError(w, http.StatusNotFound, "not_found", "定时任务不存在")
	case errors.Is(err, scheduler.ErrProtectedJob):
		writeError(w, http.StatusForbidden, "protected_job", "系统内置定时任务不可删除，请改为停用")
	case err != nil:
		logx.WithContext(r.Context()).Errorf("删除定时任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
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
