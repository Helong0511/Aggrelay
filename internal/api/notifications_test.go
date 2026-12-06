package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/notify"
)

type stubNotificationStore struct {
	items     []*notify.Notification
	listOpts  notify.ListOptions
	listErr   error
	unread    int64
	unreadErr error
	readID    string
	readErr   error
	readCalls int
}

func (s *stubNotificationStore) ListByUser(_ context.Context, _, _ string, opts notify.ListOptions) ([]*notify.Notification, error) {
	s.listOpts = opts
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.items, nil
}
func (s *stubNotificationStore) UnreadCount(_ context.Context, _, _ string) (int64, error) {
	if s.unreadErr != nil {
		return 0, s.unreadErr
	}
	return s.unread, nil
}
func (s *stubNotificationStore) MarkRead(_ context.Context, _, _, id string) error {
	s.readCalls++
	s.readID = id
	return s.readErr
}

type notificationFixture struct {
	store    *stubNotificationStore
	recorder *stubRecorder
	handler  *NotificationHandler
	claims   *auth.Claims
}

func newNotificationFixture(t *testing.T, store *stubNotificationStore) *notificationFixture {
	t.Helper()
	recorder := &stubRecorder{}
	handler, err := NewNotificationHandler(store, recorder)
	if err != nil {
		t.Fatalf("构造通知处理器失败: %v", err)
	}
	return &notificationFixture{
		store:    store,
		recorder: recorder,
		handler:  handler,
		claims:   &auth.Claims{TenantID: testTenantID, UserID: uuid.NewString()},
	}
}

func (f *notificationFixture) wrap(h http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubVerifier{claims: f.claims})(h)
}

func newAuthRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Header.Set("Authorization", "Bearer test-token")
	return r
}

func sampleNotification(id string, createdAt time.Time) *notify.Notification {
	return &notify.Notification{
		ID:            id,
		TenantID:      testTenantID,
		UserID:        uuid.NewString(),
		Category:      notify.CategoryTask,
		Type:          "task.created",
		Title:         "新任务",
		Body:          "详情",
		Status:        notify.StatusUnread,
		SourceEventID: "task-1:1",
		CreatedAt:     createdAt,
	}
}

func TestListNotificationsReturnsItemsAndCursor(t *testing.T) {
	now := time.Now().UTC()
	store := &stubNotificationStore{
		items:  []*notify.Notification{sampleNotification(uuid.NewString(), now)},
		unread: 3,
	}
	fx := newNotificationFixture(t, store)
	r := newAuthRequest(http.MethodGet, "/api/v1/notifications?limit=10", nil)
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.List)(rec, r)

	if rec.Code != http.StatusOK {
		t.Fatalf("应返回 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("应禁止缓存, got %q", got)
	}
	var resp struct {
		Items       []map[string]any `json:"items"`
		Limit       int              `json:"limit"`
		NextCursor  string           `json:"next_cursor"`
		UnreadCount int              `json:"unread_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("应返回 1 条, got %d", len(resp.Items))
	}
	if resp.UnreadCount != 3 {
		t.Fatalf("未读数应为 3, got %d", resp.UnreadCount)
	}
	if store.listOpts.Limit != 10 {
		t.Fatalf("limit 应为 10, got %d", store.listOpts.Limit)
	}
}

func TestListNotificationsRejectsBadQuery(t *testing.T) {
	cases := []string{
		"/api/v1/notifications?limit=0",
		"/api/v1/notifications?limit=101",
		"/api/v1/notifications?limit=abc",
		"/api/v1/notifications?status=seen",
	}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			fx := newNotificationFixture(t, &stubNotificationStore{})
			r := newAuthRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			fx.wrap(fx.handler.List)(rec, r)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s 应返回 400, got %d", path, rec.Code)
			}
		})
	}
}

func TestListNotificationsAcceptsCursorAndStatus(t *testing.T) {
	fx := newNotificationFixture(t, &stubNotificationStore{})
	cursorID := uuid.NewString()
	// 游标必须绑定生成它的查询条件（scope + 租户 + 过滤参数），与生产契约一致。
	baseReq := newAuthRequest(http.MethodGet, "/api/v1/notifications?status=unread", nil)
	fp := listCursorFingerprint("notifications", fx.claims.TenantID, fx.claims.UserID, listQueryFilters(baseReq)...)
	cursor := encodeListCursor(time.Now().UTC(), cursorID, fp)
	r := newAuthRequest(http.MethodGet, "/api/v1/notifications?status=unread&cursor="+cursor, nil)
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.List)(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("应返回 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if fx.store.listOpts.Status != notify.StatusUnread {
		t.Fatalf("status 过滤应传递, got %q", fx.store.listOpts.Status)
	}
	if fx.store.listOpts.AfterID != cursorID {
		t.Fatalf("cursor 应解码为 after id, got %q", fx.store.listOpts.AfterID)
	}
}

func TestListNotificationsNextCursorWhenOverflow(t *testing.T) {
	now := time.Now().UTC()
	store := &stubNotificationStore{unread: 1}
	for i := 0; i < 11; i++ {
		store.items = append(store.items, sampleNotification(uuid.NewString(), now.Add(-time.Duration(i)*time.Second)))
	}
	fx := newNotificationFixture(t, store)
	r := newAuthRequest(http.MethodGet, "/api/v1/notifications?limit=10", nil)
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.List)(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("应返回 200, got %d", rec.Code)
	}
	var resp struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(resp.Items) != 10 {
		t.Fatalf("应截断到 10 条, got %d", len(resp.Items))
	}
	if resp.NextCursor == "" {
		t.Fatal("溢出时应返回 next_cursor")
	}
}

func TestMarkReadSuccess(t *testing.T) {
	fx := newNotificationFixture(t, &stubNotificationStore{})
	id := uuid.NewString()
	r := newAuthRequest(http.MethodPost, "/api/v1/notifications/"+id+"/read", nil)
	r = pathvar.WithVars(r, map[string]string{"id": id})
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.MarkRead)(rec, r)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("应返回 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if fx.store.readID != id || fx.store.readCalls != 1 {
		t.Fatalf("应标记已读一次, id=%q calls=%d", fx.store.readID, fx.store.readCalls)
	}
	if len(fx.recorder.events) != 1 {
		t.Fatalf("应记录一条审计, got %d", len(fx.recorder.events))
	}
}

func TestMarkReadInvalidIDReturnsNotFound(t *testing.T) {
	fx := newNotificationFixture(t, &stubNotificationStore{})
	r := newAuthRequest(http.MethodPost, "/api/v1/notifications/not-uuid/read", nil)
	r = pathvar.WithVars(r, map[string]string{"id": "not-uuid"})
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.MarkRead)(rec, r)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("非法 ID 应返回 404, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "notification_not_found") {
		t.Fatalf("错误码应为 notification_not_found, got %s", rec.Body.String())
	}
}

func TestMarkReadNotFoundReturnsNotFound(t *testing.T) {
	fx := newNotificationFixture(t, &stubNotificationStore{readErr: notify.ErrNotFound})
	id := uuid.NewString()
	r := newAuthRequest(http.MethodPost, "/api/v1/notifications/"+id+"/read", nil)
	r = pathvar.WithVars(r, map[string]string{"id": id})
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.MarkRead)(rec, r)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("不存在应返回 404, got %d", rec.Code)
	}
}

func TestMarkReadInvalidArgumentReturnsBadRequest(t *testing.T) {
	fx := newNotificationFixture(t, &stubNotificationStore{readErr: notify.ErrInvalidArgument})
	id := uuid.NewString()
	r := newAuthRequest(http.MethodPost, "/api/v1/notifications/"+id+"/read", nil)
	r = pathvar.WithVars(r, map[string]string{"id": id})
	rec := httptest.NewRecorder()
	fx.wrap(fx.handler.MarkRead)(rec, r)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("参数错误应返回 400, got %d", rec.Code)
	}
}
