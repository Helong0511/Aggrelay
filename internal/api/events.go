package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/event"
	"aggrelay/internal/httpx"
)

const (
	// defaultEventListLimit 是事件列表未指定 limit 时的默认单页条数。
	defaultEventListLimit = 50
)

// eventStore 抽象事件查询与死信重试，*event.PostgresStore 已实现。
type eventStore interface {
	ListByTenant(ctx context.Context, tenantID string, opts event.ListOptions) ([]*event.Event, error)
	RetryDead(ctx context.Context, tenantID, id string) (*event.Event, error)
}

// EventHandler 提供事件总览与死信重试。
type EventHandler struct {
	store eventStore
	audit audit.Recorder
}

// NewEventHandler 构造事件处理器。recorder 为空时不写审计。
func NewEventHandler(store eventStore, recorder audit.Recorder) (*EventHandler, error) {
	if store == nil {
		return nil, errors.New("事件处理器依赖不能为空")
	}
	return &EventHandler{store: store, audit: recorder}, nil
}

type eventView struct {
	ID            string     `json:"id"`
	EventType     string     `json:"event_type"`
	EventVersion  int        `json:"event_version"`
	SourceSystem  string     `json:"source_system"`
	SourceEventID string     `json:"source_event_id"`
	AggregateType string     `json:"aggregate_type"`
	AggregateID   string     `json:"aggregate_id"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	AvailableAt   time.Time  `json:"available_at"`
	LastError     string     `json:"last_error,omitempty"`
	OccurredAt    time.Time  `json:"occurred_at"`
	CreatedAt     time.Time  `json:"created_at"`
	DeliveredAt   *time.Time `json:"delivered_at,omitempty"`
}

type eventListResponse struct {
	Items      []eventView `json:"items"`
	Limit      int         `json:"limit"`
	NextCursor string      `json:"next_cursor"`
}

func newEventView(e *event.Event) eventView {
	return eventView{
		ID:            e.ID,
		EventType:     e.EventType,
		EventVersion:  e.EventVersion,
		SourceSystem:  e.SourceSystem,
		SourceEventID: e.SourceEventID,
		AggregateType: e.AggregateType,
		AggregateID:   e.AggregateID,
		Status:        e.Status,
		Attempts:      e.Attempts,
		AvailableAt:   e.AvailableAt,
		LastError:     e.LastError,
		OccurredAt:    e.OccurredAt,
		CreatedAt:     e.CreatedAt,
		DeliveredAt:   e.DeliveredAt,
	}
}

// List 处理 GET /api/v1/events：按令牌声明租户列出事件，支持状态过滤与键集游标。
func (h *EventHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fp := listCursorFingerprint("events", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	limit, status, after, afterID, err := parseEventListQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"limit 必须为 1..100 的整数，status 必须为受支持状态，cursor 必须为合法分页游标")
		return
	}

	events, err := h.store.ListByTenant(r.Context(), claims.TenantID, event.ListOptions{
		Limit:   limit,
		Status:  status,
		After:   after,
		AfterID: afterID,
	})
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询事件列表失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	hasMore := len(events) > limit
	if hasMore {
		events = events[:limit]
	}
	items := make([]eventView, 0, len(events))
	for _, e := range events {
		items = append(items, newEventView(e))
	}
	nextCursor := ""
	if hasMore && len(events) > 0 {
		last := events[len(events)-1]
		nextCursor = encodeListCursor(last.CreatedAt, last.ID, fp)
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, eventListResponse{Items: items, Limit: limit, NextCursor: nextCursor})
}

// Retry 处理 POST /api/v1/events/{id}/retry：把 dead 或 failed 事件重置为待投递。
func (h *EventHandler) Retry(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	eventID := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(eventID); err != nil {
		writeError(w, http.StatusNotFound, "event_not_found", "事件不存在")
		return
	}

	updated, err := h.store.RetryDead(r.Context(), claims.TenantID, eventID)
	if err != nil {
		switch {
		case errors.Is(err, event.ErrNotFound):
			h.record(r, claims.TenantID, claims.UserID, audit.ResultFailure,
				"event_not_found:"+eventID)
			writeError(w, http.StatusNotFound, "event_not_found", "事件不存在")
		case errors.Is(err, event.ErrConflict):
			h.record(r, claims.TenantID, claims.UserID, audit.ResultFailure,
				"event_not_retryable:"+eventID)
			writeError(w, http.StatusConflict, "event_not_retryable", "当前状态不允许重新投递")
		case errors.Is(err, event.ErrInvalidArgument):
			writeError(w, http.StatusBadRequest, "invalid_request", "事件参数无效")
		default:
			logx.WithContext(r.Context()).Errorf("重试事件失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return
	}

	h.record(r, claims.TenantID, claims.UserID, audit.ResultSuccess, "event_retry:"+eventID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, newEventView(updated))
}

// record 同步写事件审计；失败只记运行日志，不影响主业务响应。
func (h *EventHandler) record(r *http.Request, tenantID, userID, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	entry := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    audit.ActionEventRetry,
		Resource:  audit.ResourceEvent,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, entry); err != nil {
		logx.WithContext(r.Context()).Errorf("写入事件审计失败: %v", err)
	}
}

// parseEventListQuery 解析 limit、status 与 cursor。
func parseEventListQuery(r *http.Request) (int, string, time.Time, string, error) {
	query := r.URL.Query()
	limit := defaultEventListLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > event.MaxListLimit {
			return 0, "", time.Time{}, "", errors.New("非法 limit")
		}
		limit = value
	}
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && !event.ValidStatus(status) {
		return 0, "", time.Time{}, "", errors.New("非法 status")
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(query.Get("cursor")))
	if err != nil {
		return 0, "", time.Time{}, "", err
	}
	return limit, status, after, afterID, nil
}
