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
	"aggrelay/internal/httpx"
	"aggrelay/internal/notify"
)

const (
	defaultNotificationListLimit = 50
)

// notificationStore 抽象通知查询与标记已读，*notify.PostgresStore 已实现。
type notificationStore interface {
	ListByUser(ctx context.Context, tenantID, userID string, opts notify.ListOptions) ([]*notify.Notification, error)
	MarkRead(ctx context.Context, tenantID, userID, id string) error
	UnreadCount(ctx context.Context, tenantID, userID string) (int64, error)
}

// NotificationHandler 提供通知列表与标记已读。
type NotificationHandler struct {
	store notificationStore
	audit audit.Recorder
}

// NewNotificationHandler 构造通知处理器。recorder 为空时不写审计。
func NewNotificationHandler(store notificationStore, recorder audit.Recorder) (*NotificationHandler, error) {
	if store == nil {
		return nil, errors.New("通知处理器依赖不能为空")
	}
	return &NotificationHandler{store: store, audit: recorder}, nil
}

type notificationView struct {
	ID            string     `json:"id"`
	Category      string     `json:"category"`
	Type          string     `json:"type"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	Status        string     `json:"status"`
	SourceEventID string     `json:"source_event_id"`
	CreatedAt     time.Time  `json:"created_at"`
	ReadAt        *time.Time `json:"read_at,omitempty"`
}

type notificationListResponse struct {
	Items       []notificationView `json:"items"`
	Limit       int                `json:"limit"`
	NextCursor  string             `json:"next_cursor"`
	UnreadCount int64              `json:"unread_count"`
}

func newNotificationView(n *notify.Notification) notificationView {
	return notificationView{
		ID:            n.ID,
		Category:      n.Category,
		Type:          n.Type,
		Title:         n.Title,
		Body:          n.Body,
		Status:        n.Status,
		SourceEventID: n.SourceEventID,
		CreatedAt:     n.CreatedAt,
		ReadAt:        n.ReadAt,
	}
}

// List 处理 GET /api/v1/notifications：按令牌声明的租户与用户列出通知。
func (h *NotificationHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	fp := listCursorFingerprint("notifications", claims.TenantID, claims.UserID, listQueryFilters(r)...)
	if err := assertListCursorBinding(r, fp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "分页游标与当前查询条件不匹配")
		return
	}
	limit, status, after, afterID, err := parseNotificationListQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"limit 必须为 1..100 的整数，status 必须为 unread 或 read，cursor 必须为合法分页游标")
		return
	}
	items, err := h.store.ListByUser(r.Context(), claims.TenantID, claims.UserID, notify.ListOptions{
		Limit:          limit,
		Status:         status,
		AfterCreatedAt: after,
		AfterID:        afterID,
	})
	if err != nil {
		if errors.Is(err, notify.ErrInvalidArgument) {
			writeError(w, http.StatusBadRequest, "invalid_request", "查询参数无效")
			return
		}
		logx.WithContext(r.Context()).Errorf("查询通知列表失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	views := make([]notificationView, 0, len(items))
	for _, n := range items {
		views = append(views, newNotificationView(n))
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = encodeListCursor(last.CreatedAt, last.ID, fp)
	}
	unread, err := h.store.UnreadCount(r.Context(), claims.TenantID, claims.UserID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("统计未读通知失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, notificationListResponse{
		Items: views, Limit: limit, NextCursor: nextCursor, UnreadCount: unread,
	})
}

// MarkRead 处理 POST /api/v1/notifications/{id}/read：标记单条通知已读。
func (h *NotificationHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	id := pathvar.Vars(r)["id"]
	if _, err := uuid.Parse(id); err != nil {
		writeError(w, http.StatusNotFound, "notification_not_found", "通知不存在")
		return
	}
	if err := h.store.MarkRead(r.Context(), claims.TenantID, claims.UserID, id); err != nil {
		switch {
		case errors.Is(err, notify.ErrNotFound):
			h.record(r, claims, audit.ResultFailure, "notification_not_found:"+id)
			writeError(w, http.StatusNotFound, "notification_not_found", "通知不存在")
		case errors.Is(err, notify.ErrInvalidArgument):
			writeError(w, http.StatusBadRequest, "invalid_request", "通知标识无效")
		default:
			logx.WithContext(r.Context()).Errorf("标记通知已读失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return
	}
	h.record(r, claims, audit.ResultSuccess, "notification_read:"+id)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func (h *NotificationHandler) record(r *http.Request, claims *auth.Claims, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	entry := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    audit.ActionNotificationRead,
		Resource:  audit.ResourceNotification,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, entry); err != nil {
		logx.WithContext(r.Context()).Errorf("写入通知审计失败: %v", err)
	}
}

func parseNotificationListQuery(r *http.Request) (int, string, time.Time, string, error) {
	query := r.URL.Query()
	limit := defaultNotificationListLimit
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			return 0, "", time.Time{}, "", errors.New("非法 limit")
		}
		limit = value
	}
	status := strings.TrimSpace(query.Get("status"))
	if status != "" && status != notify.StatusUnread && status != notify.StatusRead {
		return 0, "", time.Time{}, "", errors.New("非法 status")
	}
	after, afterID, err := decodeListCursor(strings.TrimSpace(query.Get("cursor")))
	if err != nil {
		return 0, "", time.Time{}, "", err
	}
	return limit, status, after, afterID, nil
}
