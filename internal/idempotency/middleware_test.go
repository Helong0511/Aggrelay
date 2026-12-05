package idempotency

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
)

const (
	claimTenant = "11111111-1111-1111-1111-111111111111"
	claimUser   = "22222222-2222-2222-2222-222222222222"
	validKeyStr = "order-20261127-0001"
)

type staticVerifier struct {
	claims *auth.Claims
	err    error
}

func (s staticVerifier) Verify(string, time.Time) (*auth.Claims, error) {
	return s.claims, s.err
}

type fakeStore struct {
	existing *Record
	created  bool
	claimErr error

	completeErr error
	releaseErr  error
	deleteErr   error

	claimCalls    int
	completeCalls int
	releaseCalls  int
	deleteCalls   int

	lastCompleteStatus int
	lastContentType    string
	lastBody           []byte
}

func (f *fakeStore) Claim(context.Context, Record) (*Record, bool, error) {
	f.claimCalls++
	return f.existing, f.created, f.claimErr
}

func (f *fakeStore) Complete(_ context.Context, _ string, status int, contentType string, body []byte, _ time.Time) error {
	f.completeCalls++
	f.lastCompleteStatus = status
	f.lastContentType = contentType
	f.lastBody = body
	return f.completeErr
}

func (f *fakeStore) Release(context.Context, string) error {
	f.releaseCalls++
	return f.releaseErr
}

func (f *fakeStore) DeleteExpired(context.Context, time.Time, int) (int64, error) {
	f.deleteCalls++
	return 0, f.deleteErr
}

type fakeRecorder struct {
	events []audit.Event
	err    error
}

func (f *fakeRecorder) Record(_ context.Context, e audit.Event) error {
	f.events = append(f.events, e)
	return f.err
}

func testClaims() *auth.Claims {
	return &auth.Claims{TenantID: claimTenant, UserID: claimUser}
}

func authedHandler(mw *Middleware, next http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(staticVerifier{claims: testClaims()})(mw.Wrap(next))
}

func newTestRequest(body, key string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:54321"
	r.Header.Set("Authorization", "Bearer token")
	if key != "" {
		r.Header.Set(HeaderKey, key)
	}
	return r
}

func mustMiddleware(t *testing.T, store Store, recorder audit.Recorder) *Middleware {
	t.Helper()
	mw, err := New(store, recorder)
	if err != nil {
		t.Fatalf("构造幂等中间件失败: %v", err)
	}
	return mw
}

func TestWrapRequiresClaims(t *testing.T) {
	store := &fakeStore{created: true}
	mw := mustMiddleware(t, store, nil)
	called := false
	handler := mw.Wrap(func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	r := newTestRequest(`{}`, validKeyStr)
	r.Header.Del("Authorization")
	handler(rec, r)

	if called {
		t.Fatal("缺少认证声明时不应调用下游处理函数")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("应返回 401，实际 %d", rec.Code)
	}
	if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("401 应设置 WWW-Authenticate: Bearer, got %q", got)
	}
}

func TestWrapRequiresValidKey(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{name: "缺少幂等键", key: ""},
		{name: "过短", key: "short"},
		{name: "包含空白", key: "bad key with space"},
		{name: "包含非法字符", key: "order/20261127/0001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{created: true}
			mw := mustMiddleware(t, store, nil)
			called := false
			handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

			rec := httptest.NewRecorder()
			handler(rec, newTestRequest(`{}`, tc.key))

			if called {
				t.Fatal("非法幂等键不应进入下游处理器")
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("应返回 400，实际 %d", rec.Code)
			}
			assertCode(t, rec, "invalid_idempotency_key")
			if store.claimCalls != 0 {
				t.Fatal("非法幂等键不应触达存储")
			}
		})
	}
}

func TestWrapExecutesAndRecordsFirstRequest(t *testing.T) {
	store := &fakeStore{created: true}
	mw := mustMiddleware(t, store, nil)
	handler := authedHandler(mw, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	})

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(`{"username":"alice"}`, validKeyStr))

	if rec.Code != http.StatusCreated {
		t.Fatalf("应返回 201，实际 %d", rec.Code)
	}
	if got := rec.Header().Get(ReplayHeader); got != "" {
		t.Fatalf("首次请求不应标记重放，got %q", got)
	}
	if want := `{"username":"alice"}`; rec.Body.String() != want {
		t.Fatalf("下游处理器应收到还原后的请求体，实际 %q", rec.Body.String())
	}
	if store.completeCalls != 1 {
		t.Fatalf("应写回 1 次幂等结果，实际 %d", store.completeCalls)
	}
	if store.lastCompleteStatus != http.StatusCreated {
		t.Fatalf("写回状态码期望 201，实际 %d", store.lastCompleteStatus)
	}
	if store.lastContentType != "application/json; charset=utf-8" {
		t.Fatalf("写回 Content-Type 不匹配: %q", store.lastContentType)
	}
	if string(store.lastBody) != rec.Body.String() {
		t.Fatalf("写回响应体应等于客户端响应: %q", string(store.lastBody))
	}
	if store.releaseCalls != 0 {
		t.Fatal("成功请求不应释放占位")
	}
}

func TestWrapReplaysCompletedResult(t *testing.T) {
	body := `{"username":"alice"}`
	store := &fakeStore{existing: &Record{
		Status:              StatusCompleted,
		RequestHash:         hashRequest([]byte(body)),
		ResponseStatus:      http.StatusCreated,
		ResponseContentType: "application/json; charset=utf-8",
		ResponseBody:        []byte(`{"id":"user-1"}`),
	}}
	mw := mustMiddleware(t, store, nil)
	called := false
	handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(body, validKeyStr))

	if called {
		t.Fatal("已完成请求应重放，不应再次执行下游处理器")
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("应重放首次状态码 201，实际 %d", rec.Code)
	}
	if got := rec.Header().Get(ReplayHeader); got != "true" {
		t.Fatalf("重放应设置 %s: true，实际 %q", ReplayHeader, got)
	}
	if rec.Body.String() != `{"id":"user-1"}` {
		t.Fatalf("重放响应体不匹配: %q", rec.Body.String())
	}
	if store.completeCalls != 0 {
		t.Fatal("重放不应再次写回")
	}
}

func TestWrapConflictsOnDifferentRequest(t *testing.T) {
	store := &fakeStore{existing: &Record{
		Status:      StatusCompleted,
		RequestHash: strings.Repeat("0", 64),
	}}
	recorder := &fakeRecorder{}
	mw := mustMiddleware(t, store, recorder)
	called := false
	handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(`{"username":"alice"}`, validKeyStr))

	if called {
		t.Fatal("同键不同请求不应执行下游处理器")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("应返回 409，实际 %d", rec.Code)
	}
	assertCode(t, rec, "idempotency_key_reused")
	if len(recorder.events) != 1 {
		t.Fatalf("应写入 1 条冲突审计，实际 %d", len(recorder.events))
	}
	event := recorder.events[0]
	if event.Action != audit.ActionIdempotencyConflict || event.Result != audit.ResultFailure {
		t.Fatalf("审计事件不匹配: %+v", event)
	}
	if event.TenantID != claimTenant || event.UserID != claimUser {
		t.Fatalf("审计应记录声明中的租户与用户: %+v", event)
	}
}

func TestWrapRejectsConcurrentRequest(t *testing.T) {
	body := `{"username":"alice"}`
	store := &fakeStore{existing: &Record{
		Status:      StatusInProgress,
		RequestHash: hashRequest([]byte(body)),
	}}
	mw := mustMiddleware(t, store, nil)
	called := false
	handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(body, validKeyStr))

	if called {
		t.Fatal("处理中的幂等键不应执行下游处理器")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("应返回 409，实际 %d", rec.Code)
	}
	assertCode(t, rec, "idempotency_in_progress")
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After 期望 1，实际 %q", got)
	}
}

func TestWrapReleasesClaimOnServerError(t *testing.T) {
	store := &fakeStore{created: true}
	mw := mustMiddleware(t, store, nil)
	handler := authedHandler(mw, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(`{}`, validKeyStr))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("应透传 500，实际 %d", rec.Code)
	}
	if store.releaseCalls != 1 {
		t.Fatalf("5xx 应释放占位 1 次，实际 %d", store.releaseCalls)
	}
	if store.completeCalls != 0 {
		t.Fatal("5xx 不应写回完成记录")
	}
}

func TestWrapClaimFailureFailsClosed(t *testing.T) {
	store := &fakeStore{claimErr: context.DeadlineExceeded}
	mw := mustMiddleware(t, store, nil)
	called := false
	handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(`{}`, validKeyStr))

	if called {
		t.Fatal("无法占位时不应执行业务，避免重复副作用")
	}
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("应返回 500，实际 %d", rec.Code)
	}
}

func TestWrapCompleteFailureStillReturnsResponse(t *testing.T) {
	store := &fakeStore{created: true, completeErr: ErrLeaseLost}
	mw := mustMiddleware(t, store, nil)
	handler := authedHandler(mw, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(`{}`, validKeyStr))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("写回失败不应改变业务响应，实际 %d", rec.Code)
	}
	if store.completeCalls != 1 {
		t.Fatalf("应尝试写回 1 次，实际 %d", store.completeCalls)
	}
	if store.releaseCalls != 0 {
		t.Fatal("写回失败不应立即释放占位，避免重复副作用")
	}
}

func TestWrapRejectsOversizeBody(t *testing.T) {
	store := &fakeStore{created: true}
	mw := mustMiddleware(t, store, nil)
	called := false
	handler := authedHandler(mw, func(http.ResponseWriter, *http.Request) { called = true })

	rec := httptest.NewRecorder()
	handler(rec, newTestRequest(strings.Repeat("x", maxRequestBodyBytes+1), validKeyStr))

	if called {
		t.Fatal("超过请求体上限不应进入下游处理器")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("应返回 413，实际 %d", rec.Code)
	}
	if store.claimCalls != 0 {
		t.Fatal("超限请求不应触达存储")
	}
}

func TestRunCleanupRunsImmediatelyAndStops(t *testing.T) {
	store := &fakeStore{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	RunCleanup(ctx, store, time.Hour)
	if store.deleteCalls != 1 {
		t.Fatalf("启动时应清理 1 次，实际 %d", store.deleteCalls)
	}
}

func assertCode(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应应为合法 JSON: %v", err)
	}
	if body["code"] != want {
		t.Fatalf("错误码期望 %q，实际 %q", want, body["code"])
	}
	if body["message"] == "" {
		t.Fatal("错误消息不能为空")
	}
}
