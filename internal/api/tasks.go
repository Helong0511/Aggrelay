package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/task"
)

const (
	// maxTaskBodyBytes 是任务相关请求体的字节上限。
	maxTaskBodyBytes = 16 << 10
	// defaultTaskListLimit 是任务列表未指定 limit 时的默认单页条数。
	defaultTaskListLimit = 50
)

// taskStore 抽象任务与回执存取，*task.PostgresStore 已实现。
type taskStore interface {
	Create(ctx context.Context, t *task.Task) error
	GetByTenantAndID(ctx context.Context, tenantID, id string) (*task.Task, error)
	ListByTenant(ctx context.Context, tenantID string, opts task.ListOptions) ([]*task.Task, error)
	ListReceipts(ctx context.Context, tenantID, taskID string) ([]*task.Receipt, error)
	SubmitReceipt(ctx context.Context, tenantID, taskID, submitterID, content string) (*task.Task, *task.Receipt, error)
	Accept(ctx context.Context, tenantID, taskID, actorID string) (*task.Task, error)
	Reject(ctx context.Context, tenantID, taskID, actorID string) (*task.Task, error)
	Cancel(ctx context.Context, tenantID, taskID, actorID string) (*task.Task, error)
}

// TaskHandler 提供任务下达、回执提交与验收状态迁移。
type TaskHandler struct {
	store taskStore
	audit audit.Recorder
}

// NewTaskHandler 构造任务处理器。recorder 为空时不写审计。
func NewTaskHandler(store taskStore, recorder audit.Recorder) (*TaskHandler, error) {
	if store == nil {
		return nil, errors.New("任务处理器依赖不能为空")
	}
	return &TaskHandler{store: store, audit: recorder}, nil
}

type createTaskRequest struct {
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	AssigneeUserID string     `json:"assignee_user_id"`
	DueAt          *time.Time `json:"due_at"`
}

type submitReceiptRequest struct {
	Content string `json:"content"`
}

type taskView struct {
	ID             string     `json:"id"`
	TenantID       string     `json:"tenant_id"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	AssigneeUserID string     `json:"assignee_user_id"`
	CreatorUserID  string     `json:"creator_user_id"`
	Status         string     `json:"status"`
	DueAt          *time.Time `json:"due_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	Version        int        `json:"version"`
}

type receiptView struct {
	ID              string    `json:"id"`
	TaskID          string    `json:"task_id"`
	SubmitterUserID string    `json:"submitter_user_id"`
	Content         string    `json:"content"`
	CreatedAt       time.Time `json:"created_at"`
}

type taskListResponse struct {
	Items      []taskView `json:"items"`
	Limit      int        `json:"limit"`
	NextCursor string     `json:"next_cursor"`
}

type taskDetailResponse struct {
	Task     taskView      `json:"task"`
	Receipts []receiptView `json:"receipts"`
}

type submitReceiptResponse struct {
	Task    taskView    `json:"task"`
	Receipt receiptView `json:"receipt"`
}

func newTaskView(t *task.Task) taskView {
	return taskView{
		ID:             t.ID,
		TenantID:       t.TenantID,
		Title:          t.Title,
		Description:    t.Description,
		AssigneeUserID: t.AssigneeUserID,
		CreatorUserID:  t.CreatorUserID,
		Status:         t.Status,
		DueAt:          t.DueAt,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
		Version:        t.Version,
	}
}

func newReceiptView(r *task.Receipt) receiptView {
	return receiptView{
		ID:              r.ID,
		TaskID:          r.TaskID,
		SubmitterUserID: r.SubmitterUserID,
		Content:         r.Content,
		CreatedAt:       r.CreatedAt,
	}
}

// Create 处理 POST /api/v1/tasks：在当前租户内下达任务。
// 创建人取自令牌声明，负责人必须为合法 UUID，状态固定为 pending。
func (h *TaskHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxTaskBodyBytes)
	var req createTaskRequest
	if err := httpx.DecodeBody(w, r, maxTaskBodyBytes, &req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过上限")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	created := &task.Task{
		ID:             uuid.NewString(),
		TenantID:       claims.TenantID,
		Title:          req.Title,
		Description:    req.Description,
		AssigneeUserID: strings.TrimSpace(req.AssigneeUserID),
		CreatorUserID:  claims.UserID,
		Status:         task.StatusPending,
		DueAt:          req.DueAt,
	}
	if err := h.store.Create(r.Context(), created); err != nil {
		h.writeStoreError(w, r, claims, audit.ActionTaskCreate, "", err)
		return
	}

	h.record(r, claims.TenantID, claims.UserID, audit.ActionTaskCreate, audit.ResultSuccess,
		"created_task:"+created.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, newTaskView(created))
}

// List 处理 GET /api/v1/tasks：按令牌声明租户列出任务，支持状态过滤与键集游标。
func (h *TaskHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fp := listCursorFingerprint("tasks", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	limit, status, title, after, afterID, err := parseTaskListQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"limit 必须为 1..100 的整数，status 必须为受支持状态，cursor 必须为合法分页游标")
		return
	}

	tasks, err := h.store.ListByTenant(r.Context(), claims.TenantID, task.ListOptions{
		Limit:   limit,
		Status:  status,
		Title:   title,
		After:   after,
		AfterID: afterID,
	})
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询任务列表失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	hasMore := len(tasks) > limit
	if hasMore {
		tasks = tasks[:limit]
	}
	items := make([]taskView, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, newTaskView(t))
	}
	nextCursor := ""
	if hasMore && len(tasks) > 0 {
		last := tasks[len(tasks)-1]
		nextCursor = encodeListCursor(last.CreatedAt, last.ID, fp)
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, taskListResponse{Items: items, Limit: limit, NextCursor: nextCursor})
}

// Get 处理 GET /api/v1/tasks/{id}：返回任务详情与全部回执。
// 跨租户、非法标识与不存在的任务统一返回 404，避免存在性探测。
func (h *TaskHandler) Get(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	taskID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(taskID); err != nil {
		writeError(w, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}

	found, err := h.store.GetByTenantAndID(r.Context(), claims.TenantID, taskID)
	if err != nil {
		if errors.Is(err, task.ErrNotFound) {
			writeError(w, http.StatusNotFound, "task_not_found", "任务不存在")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询任务失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	receipts, err := h.store.ListReceipts(r.Context(), claims.TenantID, taskID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询任务回执失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	items := make([]receiptView, 0, len(receipts))
	for _, receipt := range receipts {
		items = append(items, newReceiptView(receipt))
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, taskDetailResponse{Task: newTaskView(found), Receipts: items})
}

// SubmitReceipt 处理 POST /api/v1/tasks/{id}/receipts：任务负责人提交回执。
// 仅 pending 或 rejected 可提交，成功后任务迁移为 submitted；其他用户返回 403。
func (h *TaskHandler) SubmitReceipt(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	taskID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(taskID); err != nil {
		writeError(w, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxTaskBodyBytes)
	var req submitReceiptRequest
	if err := httpx.DecodeBody(w, r, maxTaskBodyBytes, &req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过上限")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	updated, receipt, err := h.store.SubmitReceipt(r.Context(), claims.TenantID, taskID,
		claims.UserID, req.Content)
	if err != nil {
		h.writeStoreError(w, r, claims, audit.ActionTaskReceiptSubmit, taskID, err)
		return
	}

	h.record(r, claims.TenantID, claims.UserID, audit.ActionTaskReceiptSubmit, audit.ResultSuccess,
		"submitted_receipt:"+receipt.ID+" task:"+taskID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, submitReceiptResponse{
		Task:    newTaskView(updated),
		Receipt: newReceiptView(receipt),
	})
}

// Accept 处理 POST /api/v1/tasks/{id}/accept：任务创建人验收 submitted 任务。
func (h *TaskHandler) Accept(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, audit.ActionTaskAccept, h.store.Accept)
}

// Reject 处理 POST /api/v1/tasks/{id}/reject：任务创建人驳回 submitted 任务。
func (h *TaskHandler) Reject(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, audit.ActionTaskReject, h.store.Reject)
}

// Cancel 处理 POST /api/v1/tasks/{id}/cancel：任务创建人取消 pending 或 submitted 任务。
func (h *TaskHandler) Cancel(w http.ResponseWriter, r *http.Request) {
	h.transition(w, r, audit.ActionTaskCancel, h.store.Cancel)
}

// transition 统一处理验收、驳回与取消，只在成功时返回最新任务。
func (h *TaskHandler) transition(w http.ResponseWriter, r *http.Request, action string,
	apply func(ctx context.Context, tenantID, taskID, actorID string) (*task.Task, error)) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	taskID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(taskID); err != nil {
		writeError(w, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}

	updated, err := apply(r.Context(), claims.TenantID, taskID, claims.UserID)
	if err != nil {
		h.writeStoreError(w, r, claims, action, taskID, err)
		return
	}

	h.record(r, claims.TenantID, claims.UserID, action, audit.ResultSuccess,
		"task:"+taskID+" status:"+updated.Status)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, newTaskView(updated))
}

// writeStoreError 把存储层错误映射为稳定错误码；失败分支同步写审计，但不影响响应。
func (h *TaskHandler) writeStoreError(w http.ResponseWriter, r *http.Request, claims *auth.Claims,
	action, taskID string, err error) {
	switch {
	case errors.Is(err, task.ErrNotFound):
		h.record(r, claims.TenantID, claims.UserID, action, audit.ResultFailure,
			"task_not_found:"+taskID)
		writeError(w, http.StatusNotFound, "task_not_found", "任务不存在")
	case errors.Is(err, task.ErrForbidden):
		h.record(r, claims.TenantID, claims.UserID, action, audit.ResultFailure,
			"forbidden_actor:"+taskID)
		writeError(w, http.StatusForbidden, "forbidden_actor", "当前用户无权执行该操作")
	case errors.Is(err, task.ErrConflict):
		h.record(r, claims.TenantID, claims.UserID, action, audit.ResultFailure,
			"task_state_conflict:"+taskID)
		writeError(w, http.StatusConflict, "task_state_conflict", "任务状态已变化，请刷新后重试")
	case errors.Is(err, task.ErrInvalidArgument):
		writeError(w, http.StatusBadRequest, "invalid_request", "任务参数无效")
	default:
		logx.WithContext(r.Context()).Errorf("任务操作失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// record 同步写任务审计；失败只记运行日志，不影响主业务响应。
func (h *TaskHandler) record(r *http.Request, tenantID, userID, action, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    action,
		Resource:  audit.ResourceTask,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入任务审计失败: %v", err)
	}
}

// parseTaskListQuery 解析 limit、status、q 与 cursor。
// limit 缺省 50、范围 1..task.MaxListLimit；status 为空或受支持状态；
// q 为标题子串过滤（大小写不敏感）；
// cursor 复用文件列表的不透明键集游标格式。
func parseTaskListQuery(r *http.Request) (int, string, string, time.Time, string, error) {
	query := r.URL.Query()
	limit := defaultTaskListLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > task.MaxListLimit {
			return 0, "", "", time.Time{}, "", errors.New("非法 limit")
		}
		limit = value
	}
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && !task.ValidStatus(status) {
		return 0, "", "", time.Time{}, "", errors.New("非法 status")
	}
	title := strings.TrimSpace(query.Get("q"))
	if len(title) > task.MaxTitleBytes || !utf8.ValidString(title) {
		return 0, "", "", time.Time{}, "", errors.New("非法标题过滤")
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(query.Get("cursor")))
	if err != nil {
		return 0, "", "", time.Time{}, "", err
	}
	return limit, status, title, after, afterID, nil
}
