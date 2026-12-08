package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/userlife"
)

type fakeLifecycleStore struct {
	account     *userlife.Account
	logs        []userlife.StatusLog
	err         error
	lastInput   userlife.TransitionInput
	lastLimit   int
	transitions int
}

func (f *fakeLifecycleStore) Get(context.Context, string, string) (*userlife.Account, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.account == nil {
		return &userlife.Account{ID: testTargetUserID, Status: userlife.StatusActive}, nil
	}
	return f.account, nil
}

func (f *fakeLifecycleStore) ListLogs(
	_ context.Context, _, _ string, limit int,
) ([]userlife.StatusLog, error) {
	f.lastLimit = limit
	return f.logs, f.err
}

func (f *fakeLifecycleStore) Transition(
	_ context.Context, input userlife.TransitionInput,
) (*userlife.Account, error) {
	f.transitions++
	f.lastInput = input
	if f.err != nil {
		return nil, f.err
	}
	return &userlife.Account{ID: input.UserID, Status: userlife.StatusFrozen}, nil
}

type fakeLifecycleRoles struct {
	roles []string
	err   error
}

func (f fakeLifecycleRoles) RolesForUser(string, string) ([]string, error) {
	return f.roles, f.err
}

func newLifecycleHandler(t *testing.T, store *fakeLifecycleStore) *LifecycleHandler {
	t.Helper()
	h, err := NewLifecycleHandler(store, fakeLifecycleRoles{roles: []string{"admin"}})
	if err != nil {
		t.Fatalf("构造生命周期处理器失败: %v", err)
	}
	return h
}

func newLifecycleRequest(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	return pathvar.WithVars(r, map[string]string{"id": testTargetUserID})
}

func TestLifecycleGetAndListLogs(t *testing.T) {
	store := &fakeLifecycleStore{
		account: &userlife.Account{ID: testTargetUserID, Status: userlife.StatusActive},
		logs:    []userlife.StatusLog{{ID: "log-1", Operation: userlife.OperationFreeze}},
	}
	h := newLifecycleHandler(t, store)

	w := httptest.NewRecorder()
	withClaims(h.GetLifecycle)(w, newLifecycleRequest(http.MethodGet,
		"/api/v1/users/"+testTargetUserID+"/lifecycle", ""))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"active"`) {
		t.Fatalf("查询生命周期响应异常: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	withClaims(h.ListLifecycleLogs)(w, newLifecycleRequest(http.MethodGet,
		"/api/v1/users/"+testTargetUserID+"/lifecycle/logs?limit=20", ""))
	if w.Code != http.StatusOK || store.lastLimit != 20 ||
		!strings.Contains(w.Body.String(), `"operation":"freeze"`) {
		t.Fatalf("查询生命周期流水响应异常: %d %s", w.Code, w.Body.String())
	}
}

func TestLifecycleFreezeBuildsTrustedTransitionInput(t *testing.T) {
	store := &fakeLifecycleStore{}
	h := newLifecycleHandler(t, store)
	w := httptest.NewRecorder()
	withClaims(h.Freeze)(w, newLifecycleRequest(http.MethodPost,
		"/api/v1/users/"+testTargetUserID+"/lifecycle/freeze",
		`{"reason":"风控核查","remark":"工单 OP-1","confirm":true}`))

	if w.Code != http.StatusOK {
		t.Fatalf("冻结应成功: %d %s", w.Code, w.Body.String())
	}
	input := store.lastInput
	if input.TenantID != testTenantID || input.UserID != testTargetUserID ||
		input.ActorUserID != testAdminID || input.OperatorID != testAdminID ||
		input.Operation != userlife.OperationFreeze || !input.ActorIsAdmin || !input.Confirm {
		t.Fatalf("状态迁移输入不完整: %+v", input)
	}
	if input.OperatorUsername != "admin" || input.Reason != "风控核查" {
		t.Fatalf("操作人或原因未透传: %+v", input)
	}
}

func TestLifecycleOperationMethods(t *testing.T) {
	cases := []struct {
		name      string
		method    func(*LifecycleHandler) http.HandlerFunc
		operation string
	}{
		{"解冻", func(h *LifecycleHandler) http.HandlerFunc { return h.Unfreeze }, userlife.OperationUnfreeze},
		{"禁用", func(h *LifecycleHandler) http.HandlerFunc { return h.Disable }, userlife.OperationDisable},
		{"恢复", func(h *LifecycleHandler) http.HandlerFunc { return h.Restore }, userlife.OperationRestore},
		{"锁定", func(h *LifecycleHandler) http.HandlerFunc { return h.Lock }, userlife.OperationLock},
		{"申请注销", func(h *LifecycleHandler) http.HandlerFunc { return h.CloseRequest }, userlife.OperationCloseRequest},
		{"取消注销", func(h *LifecycleHandler) http.HandlerFunc { return h.CloseCancel }, userlife.OperationCloseCancel},
		{"确认注销", func(h *LifecycleHandler) http.HandlerFunc { return h.CloseConfirm }, userlife.OperationCloseConfirm},
		{"恢复注销", func(h *LifecycleHandler) http.HandlerFunc { return h.RestoreClosed }, userlife.OperationRestoreClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeLifecycleStore{}
			h := newLifecycleHandler(t, store)
			w := httptest.NewRecorder()
			withClaims(tc.method(h))(w, newLifecycleRequest(http.MethodPost, "/", `{"reason":"操作原因","confirm":true}`))
			if w.Code != http.StatusOK || store.lastInput.Operation != tc.operation {
				t.Fatalf("操作映射错误: status=%d input=%+v", w.Code, store.lastInput)
			}
		})
	}
}

func TestLifecycleErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"确认", userlife.ErrConfirmationRequired, 400, "confirmation_required"},
		{"原因", userlife.ErrReasonRequired, 400, "reason_required"},
		{"迁移", userlife.ErrInvalidTransition, 400, "invalid_transition"},
		{"参数", userlife.ErrInvalidArgument, 400, "invalid_request"},
		{"不存在", userlife.ErrNotFound, 404, "not_found"},
		{"无权限", userlife.ErrForbidden, 403, "forbidden"},
		{"目标管理员", userlife.ErrTargetAdmin, 403, "target_admin_forbidden"},
		{"自锁", userlife.ErrSelfLockout, 403, "self_lockout_forbidden"},
		{"最后管理员", userlife.ErrLastAdmin, 403, "last_admin_required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeLifecycleError(w, tc.err)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), `"`+tc.code+`"`) {
				t.Fatalf("错误映射异常: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestLifecycleCloseBlockedIncludesBlockers(t *testing.T) {
	w := httptest.NewRecorder()
	writeLifecycleError(w, &userlife.CloseBlockedError{Blockers: []userlife.CloseBlockerItem{{
		Code: "unfinished_task", Message: "仍有未完成任务", Ref: "task-1",
	}}})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"blockers"`) ||
		!strings.Contains(w.Body.String(), `"unfinished_task"`) {
		t.Fatalf("注销阻断响应异常: %d %s", w.Code, w.Body.String())
	}
}

func TestLifecycleRejectsInvalidRequestBeforeStore(t *testing.T) {
	store := &fakeLifecycleStore{}
	h := newLifecycleHandler(t, store)
	w := httptest.NewRecorder()
	withClaims(h.Freeze)(w, newLifecycleRequest(http.MethodPost, "/", `{`))
	if w.Code != http.StatusBadRequest || store.transitions != 0 {
		t.Fatalf("非法请求体不得调用状态迁移: %d %+v", w.Code, store.lastInput)
	}

	w = httptest.NewRecorder()
	r := pathvar.WithVars(httptest.NewRequest(http.MethodGet, "/", nil), map[string]string{"id": "bad"})
	r.Header.Set("Authorization", "Bearer test-token")
	withClaims(h.GetLifecycle)(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法用户标识应返回 400: %d %s", w.Code, w.Body.String())
	}
}

func TestNewLifecycleHandlerValidatesDependencies(t *testing.T) {
	store := &fakeLifecycleStore{}
	if _, err := NewLifecycleHandler(nil, fakeLifecycleRoles{}); err == nil {
		t.Fatal("缺少存储应构造失败")
	}
	if _, err := NewLifecycleHandler(store, nil); err == nil {
		t.Fatal("缺少角色读取器应构造失败")
	}
	h, _ := NewLifecycleHandler(store, fakeLifecycleRoles{err: errors.New("角色库不可用")})
	w := httptest.NewRecorder()
	withClaims(h.Freeze)(w, newLifecycleRequest(http.MethodPost, "/", `{"reason":"操作原因","confirm":true}`))
	if w.Code != http.StatusInternalServerError || store.transitions != 0 {
		t.Fatalf("角色查询失败必须拒绝迁移: %d %s", w.Code, w.Body.String())
	}
}
