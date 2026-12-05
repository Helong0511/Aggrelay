package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/event"
)

type stubEventStore struct {
	listResult []*event.Event
	listErr    error
	listOpts   event.ListOptions
	retry      *event.Event
	retryErr   error
	retryHits  int
}

func (s *stubEventStore) ListByTenant(_ context.Context, _ string, opts event.ListOptions) ([]*event.Event, error) {
	s.listOpts = opts
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.listResult, nil
}

func (s *stubEventStore) RetryDead(_ context.Context, _, _ string) (*event.Event, error) {
	s.retryHits++
	if s.retryErr != nil {
		return nil, s.retryErr
	}
	return s.retry, nil
}

type eventFixture struct {
	store    *stubEventStore
	recorder *stubRecorder
	handler  *EventHandler
	claims   *auth.Claims
}

func newEventFixture(t *testing.T, store *stubEventStore) *eventFixture {
	t.Helper()
	recorder := &stubRecorder{}
	handler, err := NewEventHandler(store, recorder)
	if err != nil {
		t.Fatalf("构造事件处理器失败: %v", err)
	}
	return &eventFixture{
		store:    store,
		recorder: recorder,
		handler:  handler,
		claims:   &auth.Claims{TenantID: testTenantID, UserID: uuid.NewString()},
	}
}

func (f *eventFixture) wrap(handler http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubVerifier{claims: f.claims})(handler)
}

func sampleEventView(id string, createdAt time.Time) *event.Event {
	return &event.Event{
		ID:            id,
		TenantID:      testTenantID,
		EventType:     "task.created",
		EventVersion:  1,
		SourceSystem:  "aggrelay-api",
		SourceEventID: "task:" + id,
		AggregateType: "task",
		AggregateID:   uuid.NewString(),
		Status:        event.StatusPending,
		OccurredAt:    createdAt,
		CreatedAt:     createdAt,
		AvailableAt:   createdAt,
	}
}

func TestListEventsUsesCursorPagination(t *testing.T) {
	now := time.Now().UTC()
	store := &stubEventStore{listResult: []*event.Event{
		sampleEventView(uuid.NewString(), now),
		sampleEventView(uuid.NewString(), now.Add(-time.Minute)),
	}}
	fixture := newEventFixture(t, store)

	r := httptest.NewRequest(http.MethodGet, "/api/v1/events?limit=1&status=pending", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	fixture.wrap(fixture.handler.List)(response, r)

	if response.Code != http.StatusOK {
		t.Fatalf("列表应成功, got %d body=%s", response.Code, response.Body.String())
	}
	var payload eventListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if len(payload.Items) != 1 || payload.NextCursor == "" {
		t.Fatalf("应为 1 条并返回下一页游标: %+v", payload)
	}
	if store.listOpts.Limit != 1 || store.listOpts.Status != event.StatusPending {
		t.Fatalf("查询参数未透传: %+v", store.listOpts)
	}
}

func TestListEventsRejectsInvalidStatus(t *testing.T) {
	fixture := newEventFixture(t, &stubEventStore{})
	r := httptest.NewRequest(http.MethodGet, "/api/v1/events?status=unknown", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	fixture.wrap(fixture.handler.List)(response, r)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("非法状态应返回 400, got %d", response.Code)
	}
}

func TestRetryEventMapsConflicts(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		status    int
		errorCode string
	}{
		{"不存在", event.ErrNotFound, http.StatusNotFound, "event_not_found"},
		{"状态不允许", event.ErrConflict, http.StatusConflict, "event_not_retryable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newEventFixture(t, &stubEventStore{retryErr: tc.err})
			response := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/api/v1/events/x/retry", nil)
			r.Header.Set("Authorization", "Bearer test-token")
			r = pathvar.WithVars(r, map[string]string{"id": uuid.NewString()})

			fixture.wrap(fixture.handler.Retry)(response, r)
			if response.Code != tc.status {
				t.Fatalf("期望 %d, got %d", tc.status, response.Code)
			}
			if !containsCode(response.Body.Bytes(), tc.errorCode) {
				t.Fatalf("错误码不匹配: %s", response.Body.String())
			}
		})
	}
}

func TestRetryEventSuccessWritesAudit(t *testing.T) {
	retried := sampleEventView(uuid.NewString(), time.Now().UTC())
	retried.Status = event.StatusPending
	fixture := newEventFixture(t, &stubEventStore{retry: retried})
	response := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/events/x/retry", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	r = pathvar.WithVars(r, map[string]string{"id": retried.ID})

	fixture.wrap(fixture.handler.Retry)(response, r)
	if response.Code != http.StatusOK {
		t.Fatalf("重试应成功, got %d body=%s", response.Code, response.Body.String())
	}
	if len(fixture.recorder.events) != 1 || fixture.recorder.events[0].Action != "event.retry" {
		t.Fatalf("应写入重试审计: %+v", fixture.recorder.events)
	}
}

func TestRetryEventRejectsInvalidID(t *testing.T) {
	fixture := newEventFixture(t, &stubEventStore{retryErr: errors.New("should not call")})
	response := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/events/x/retry", nil)
	r.Header.Set("Authorization", "Bearer test-token")
	r = pathvar.WithVars(r, map[string]string{"id": "bad"})

	fixture.wrap(fixture.handler.Retry)(response, r)
	if response.Code != http.StatusNotFound || fixture.store.retryHits != 0 {
		t.Fatalf("非法标识应直接返回 404, got %d hits=%d", response.Code, fixture.store.retryHits)
	}
}

func containsCode(body []byte, code string) bool {
	var payload map[string]string
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}
	return payload["code"] == code
}
