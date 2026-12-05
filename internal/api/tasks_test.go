package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/task"
)

const (
	testTaskCreatorID  = "33333333-3333-3333-3333-333333333333"
	testTaskAssigneeID = "44444444-4444-4444-4444-444444444444"
)

// stubTaskStore 是任务存取的进程内桩实现，覆盖处理器各错误分支。
type stubTaskStore struct {
	createErr   error
	createHits  int
	created     *task.Task
	getResult   *task.Task
	getErr      error
	listResult  []*task.Task
	listErr     error
	listOpts    task.ListOptions
	listHits    int
	receipts    []*task.Receipt
	receiptsErr error
	submitTask  *task.Task
	submitRec   *task.Receipt
	submitErr   error
	submitActor string
	actionTask  *task.Task
	actionErr   error
	actionActor string
}

func (s *stubTaskStore) Create(_ context.Context, t *task.Task) error {
	s.createHits++
	if s.createErr != nil {
		return s.createErr
	}
	s.created = t
	return nil
}

func (s *stubTaskStore) GetByTenantAndID(_ context.Context, _, _ string) (*task.Task, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return s.getResult, nil
}

func (s *stubTaskStore) ListByTenant(_ context.Context, _ string, opts task.ListOptions) ([]*task.Task, error) {
	s.listHits++
	s.listOpts = opts
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.listResult, nil
}

func (s *stubTaskStore) ListReceipts(_ context.Context, _, _ string) ([]*task.Receipt, error) {
	if s.receiptsErr != nil {
		return nil, s.receiptsErr
	}
	return s.receipts, nil
}

func (s *stubTaskStore) SubmitReceipt(_ context.Context, _, _, submitterID, _ string) (*task.Task, *task.Receipt, error) {
	s.submitActor = submitterID
	if s.submitErr != nil {
		return nil, nil, s.submitErr
	}
	return s.submitTask, s.submitRec, nil
}

func (s *stubTaskStore) Accept(_ context.Context, _, _, actorID string) (*task.Task, error) {
	return s.transition(actorID)
}

func (s *stubTaskStore) Reject(_ context.Context, _, _, actorID string) (*task.Task, error) {
	return s.transition(actorID)
}

func (s *stubTaskStore) Cancel(_ context.Context, _, _, actorID string) (*task.Task, error) {
	return s.transition(actorID)
}

func (s *stubTaskStore) transition(actorID string) (*task.Task, error) {
	s.actionActor = actorID
	if s.actionErr != nil {
		return nil, s.actionErr
	}
	return s.actionTask, nil
}

type taskFixture struct {
	store    *stubTaskStore
	recorder *stubRecorder
	handler  *TaskHandler
}

func newTaskFixture(t *testing.T, store *stubTaskStore) *taskFixture {
	t.Helper()
	recorder := &stubRecorder{}
	handler, err := NewTaskHandler(store, recorder)
	if err != nil {
		t.Fatalf("构造任务处理器失败: %v", err)
	}
	return &taskFixture{store: store, recorder: recorder, handler: handler}
}

func taskClaims(userID string) *auth.Claims {
	return &auth.Claims{TenantID: testTenantID, UserID: userID}
}

func wrapTaskHandler(claims *auth.Claims, handler http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubVerifier{claims: claims})(handler)
}

func newTaskRequest(method, target, body string, taskID string) *http.Request {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, reader)
	r.Header.Set("Authorization", "Bearer test-token")
	if taskID != "" {
		r = pathvar.WithVars(r, map[string]string{"id": taskID})
	}
	return r
}

func sampleTask(status string) *task.Task {
	now := time.Now().UTC()
	return &task.Task{
		ID:             uuid.NewString(),
		TenantID:       testTenantID,
		Title:          "季度检查",
		Description:    "按清单执行",
		AssigneeUserID: testTaskAssigneeID,
		CreatorUserID:  testTaskCreatorID,
		Status:         status,
		CreatedAt:      now,
		UpdatedAt:      now,
		Version:        1,
	}
}

func TestCreateTaskSuccess(t *testing.T) {
	store := &stubTaskStore{}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.Create)

	body := `{"title":"季度检查","description":"按清单执行","assignee_user_id":"` + testTaskAssigneeID + `"}`
	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks", body, ""))

	if rec.Code != http.StatusCreated {
		t.Fatalf("创建任务应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("创建任务响应必须禁止缓存")
	}
	if store.created == nil || store.created.TenantID != testTenantID ||
		store.created.CreatorUserID != testTaskCreatorID ||
		store.created.AssigneeUserID != testTaskAssigneeID || store.created.Status != task.StatusPending {
		t.Fatalf("任务字段不符合预期: %+v", store.created)
	}
	var view taskView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("响应不是合法任务视图: %v", err)
	}
	if view.ID == "" || view.Status != task.StatusPending {
		t.Fatalf("响应任务视图不完整: %+v", view)
	}
	if len(fx.recorder.events) != 1 || fx.recorder.events[0].Action != audit.ActionTaskCreate {
		t.Fatalf("应写入一条创建审计，实际 %+v", fx.recorder.events)
	}
}

func TestCreateTaskInvalidRequest(t *testing.T) {
	store := &stubTaskStore{createErr: task.ErrInvalidArgument}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.Create)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks", `{"title":""}`, ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法参数应返回 400，实际 %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("错误码应为 invalid_request，实际 %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks", "not-json", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应返回 400，实际 %d", rec.Code)
	}
}

func TestListTasksUsesCursorAndStatus(t *testing.T) {
	store := &stubTaskStore{listResult: []*task.Task{
		sampleTask(task.StatusPending),
		sampleTask(task.StatusSubmitted),
		sampleTask(task.StatusAccepted),
	}}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.List)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodGet, "/api/v1/tasks?limit=2&status=pending", "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("列表应返回 200，实际 %d", rec.Code)
	}
	if store.listOpts.Limit != 2 || store.listOpts.Status != task.StatusPending {
		t.Fatalf("过滤条件未传递: %+v", store.listOpts)
	}
	var response taskListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("响应不是合法列表: %v", err)
	}
	if len(response.Items) != 2 || response.Limit != 2 || response.NextCursor == "" {
		t.Fatalf("分页结果不符合预期: %+v", response)
	}

	store.listHits = 0
	rec = httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodGet, "/api/v1/tasks?status=done", "", ""))
	if rec.Code != http.StatusBadRequest || store.listHits != 0 {
		t.Fatalf("非法状态应直接返回 400 且不查询存储，实际 %d hits=%d", rec.Code, store.listHits)
	}
}

func TestGetTaskNotFound(t *testing.T) {
	store := &stubTaskStore{getErr: task.ErrNotFound}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.Get)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodGet, "/api/v1/tasks/"+uuid.NewString(), "", uuid.NewString()))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "task_not_found") {
		t.Fatalf("不存在应返回 404 task_not_found，实际 %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodGet, "/api/v1/tasks/bad-id", "", "bad-id"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("非法标识应返回 404，实际 %d", rec.Code)
	}
}

func TestSubmitReceiptForbidden(t *testing.T) {
	store := &stubTaskStore{submitErr: task.ErrForbidden}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.SubmitReceipt)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks/x/receipts",
		`{"content":"已完成"}`, uuid.NewString()))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "forbidden_actor") {
		t.Fatalf("非负责人应返回 403 forbidden_actor，实际 %d %s", rec.Code, rec.Body.String())
	}
	if store.submitActor != testTaskCreatorID {
		t.Fatalf("提交人应来自令牌声明，实际 %q", store.submitActor)
	}
	if len(fx.recorder.events) != 1 || fx.recorder.events[0].Result != audit.ResultFailure {
		t.Fatalf("失败分支应写一条失败审计，实际 %+v", fx.recorder.events)
	}
}

func TestAcceptTaskConflicts(t *testing.T) {
	store := &stubTaskStore{actionErr: task.ErrConflict}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.Accept)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks/x/accept", "", uuid.NewString()))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "task_state_conflict") {
		t.Fatalf("状态冲突应返回 409 task_state_conflict，实际 %d %s", rec.Code, rec.Body.String())
	}
	if store.actionActor != testTaskCreatorID {
		t.Fatalf("验收人应来自令牌声明，实际 %q", store.actionActor)
	}
}

func TestAcceptTaskSuccess(t *testing.T) {
	updated := sampleTask(task.StatusAccepted)
	updated.Version = 2
	store := &stubTaskStore{actionTask: updated}
	fx := newTaskFixture(t, store)
	handler := wrapTaskHandler(taskClaims(testTaskCreatorID), fx.handler.Accept)

	rec := httptest.NewRecorder()
	handler(rec, newTaskRequest(http.MethodPost, "/api/v1/tasks/x/accept", "", updated.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("验收成功应返回 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var view taskView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("响应不是合法任务视图: %v", err)
	}
	if view.Status != task.StatusAccepted || view.Version != 2 {
		t.Fatalf("验收后任务视图不符合预期: %+v", view)
	}
	if len(fx.recorder.events) != 1 || fx.recorder.events[0].Action != audit.ActionTaskAccept {
		t.Fatalf("应写入验收审计，实际 %+v", fx.recorder.events)
	}
}
