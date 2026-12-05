package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/user"
)

const testAdminID = "22222222-2222-2222-2222-222222222222"

type stubCreateStore struct {
	created *user.User
	err     error
	hits    int
}

func (s *stubCreateStore) Create(_ context.Context, u *user.User) error {
	s.hits++
	s.created = u
	return s.err
}

type stubVerifier struct {
	claims *auth.Claims
}

func (v stubVerifier) Verify(string, time.Time) (*auth.Claims, error) {
	return v.claims, nil
}

func newCreateUserHandler(store CreateUserStore, recorder audit.Recorder) http.HandlerFunc {
	handler, err := NewCreateUserHandler(store, recorder)
	if err != nil {
		panic(err)
	}
	return auth.RequireAuth(stubVerifier{claims: &auth.Claims{
		TenantID: testTenantID,
		UserID:   testAdminID,
	}})(handler.Create)
}

func newCreateUserRequest(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/users", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	return r
}

func TestCreateUserSuccess(t *testing.T) {
	store := &stubCreateStore{}
	recorder := &stubRecorder{}
	handler := newCreateUserHandler(store, recorder)

	rec := httptest.NewRecorder()
	handler(rec, newCreateUserRequest(`{"username":" Alice_01 ","password":"strong-password"}`))

	if rec.Code != http.StatusCreated {
		t.Fatalf("创建用户应返回 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("创建用户响应必须禁止缓存，实际 %q", got)
	}
	if store.hits != 1 || store.created == nil {
		t.Fatal("应写入一次用户")
	}
	if store.created.TenantID != testTenantID {
		t.Fatalf("租户必须来自认证声明，实际 %q", store.created.TenantID)
	}
	if store.created.Username != "alice_01" {
		t.Fatalf("用户名应去空白并转小写，实际 %q", store.created.Username)
	}
	if store.created.Status != user.StatusActive {
		t.Fatalf("新用户状态应为 active，实际 %q", store.created.Status)
	}
	matched, err := auth.VerifyPassword(store.created.PasswordHash, "strong-password")
	if err != nil || !matched {
		t.Fatalf("写入的密码哈希无法校验: matched=%v err=%v", matched, err)
	}

	var resp createUserResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if resp.UserID != store.created.ID || resp.TenantID != testTenantID || resp.Username != "alice_01" {
		t.Fatalf("响应字段不匹配: %+v", resp)
	}

	if len(recorder.events) != 1 {
		t.Fatalf("应写入 1 条审计，实际 %d", len(recorder.events))
	}
	event := recorder.events[0]
	if event.Action != audit.ActionUserCreate || event.Resource != audit.ResourceUser ||
		event.Result != audit.ResultSuccess || event.UserID != testAdminID {
		t.Fatalf("审计事件不匹配: %+v", event)
	}
	if event.Reason != "created_user:"+store.created.ID {
		t.Fatalf("审计原因应包含新建用户标识，实际 %q", event.Reason)
	}
}

func TestCreateUserRejectsDuplicateUsername(t *testing.T) {
	store := &stubCreateStore{err: user.ErrConflict}
	recorder := &stubRecorder{}
	handler := newCreateUserHandler(store, recorder)

	rec := httptest.NewRecorder()
	handler(rec, newCreateUserRequest(`{"username":"alice","password":"strong-password"}`))

	assertLoginError(t, rec, http.StatusConflict, "username_exists")
	if len(recorder.events) != 1 || recorder.events[0].Result != audit.ResultFailure {
		t.Fatalf("用户名冲突应写入失败审计，实际 %+v", recorder.events)
	}
}

func TestCreateUserRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "非法 JSON", body: `{"username":`},
		{name: "用户名为空", body: `{"username":"  ","password":"strong-password"}`},
		{name: "用户名过短", body: `{"username":"ab","password":"strong-password"}`},
		{name: "用户名含中文", body: `{"username":"管理员","password":"strong-password"}`},
		{name: "用户名含空格", body: `{"username":"ad min","password":"strong-password"}`},
		{name: "密码过短", body: `{"username":"alice","password":"short"}`},
		{name: "密码为空", body: `{"username":"alice","password":""}`},
		{name: "超大请求体", body: `{"username":"alice","password":"` + strings.Repeat("a", 5000) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &stubCreateStore{}
			handler := newCreateUserHandler(store, nil)

			rec := httptest.NewRecorder()
			handler(rec, newCreateUserRequest(tc.body))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("期望 400，实际 %d: %s", rec.Code, rec.Body.String())
			}
			if store.hits != 0 {
				t.Fatal("非法输入不得写入用户")
			}
		})
	}
}

func TestCreateUserReturns500OnStoreError(t *testing.T) {
	store := &stubCreateStore{err: errors.New("connection reset")}
	recorder := &stubRecorder{}
	handler := newCreateUserHandler(store, recorder)

	rec := httptest.NewRecorder()
	handler(rec, newCreateUserRequest(`{"username":"alice","password":"strong-password"}`))

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
	if len(recorder.events) != 0 {
		t.Fatalf("存储错误不应写入成功或冲突审计，实际 %+v", recorder.events)
	}
}

func TestCreateUserRequiresAuthentication(t *testing.T) {
	handler, err := NewCreateUserHandler(&stubCreateStore{}, nil)
	if err != nil {
		t.Fatalf("构造处理器失败: %v", err)
	}

	rec := httptest.NewRecorder()
	handler.Create(rec, httptest.NewRequest(http.MethodPost, "/api/v1/users",
		strings.NewReader(`{"username":"alice","password":"strong-password"}`)))

	assertLoginError(t, rec, http.StatusUnauthorized, "unauthorized")
}

func TestCreateUserAuditFailureDoesNotBlock(t *testing.T) {
	store := &stubCreateStore{}
	handler := newCreateUserHandler(store, &stubRecorder{err: errors.New("audit down")})

	rec := httptest.NewRecorder()
	handler(rec, newCreateUserRequest(`{"username":"alice","password":"strong-password"}`))

	if rec.Code != http.StatusCreated {
		t.Fatalf("审计失败不应阻断创建，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNormalizeUsername(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{raw: " Alice ", want: "alice", ok: true},
		{raw: "user.name-1_x", want: "user.name-1_x", ok: true},
		{raw: "ab", ok: false},
		{raw: strings.Repeat("a", 129), ok: false},
		{raw: "用户名", ok: false},
		{raw: "a b", ok: false},
		{raw: "a@b", ok: false},
	}
	for _, tc := range cases {
		got, ok := user.NormalizeUsername(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("user.NormalizeUsername(%q) = (%q,%v)，期望 (%q,%v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}
