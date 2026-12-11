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
	"aggrelay/internal/tenant"
	"aggrelay/internal/user"
)

const (
	testTenantID = "11111111-1111-1111-1111-111111111111"
	testPassword = "correct-password"
	testTTL      = time.Hour
)

type stubStore struct {
	u               *user.User
	err             error
	users           []*user.User
	errs            []error
	hits            int
	username        string
	failureHits     int
	successHits     int
	loginFailureErr error
	loginSuccessErr error
	roles           map[string]bool
	roleErr         error
}

func (s *stubStore) HasRole(_ context.Context, _, _, role string) (bool, error) {
	if s.roleErr != nil {
		return false, s.roleErr
	}
	return s.roles[role], nil
}

func (s *stubStore) FindByUsername(_ context.Context, _, username string) (*user.User, error) {
	s.hits++
	s.username = username
	if len(s.users) > 0 {
		index := s.hits - 1
		if index >= len(s.users) {
			index = len(s.users) - 1
		}
		var err error
		if index < len(s.errs) {
			err = s.errs[index]
		}
		return s.users[index], err
	}
	return s.u, s.err
}

func (s *stubStore) RecordLoginFailure(context.Context, string, string, int, time.Duration) error {
	s.failureHits++
	return s.loginFailureErr
}

func (s *stubStore) RecordLoginSuccess(context.Context, string, string) error {
	s.successHits++
	return s.loginSuccessErr
}

type stubIssuer struct {
	token  string
	err    error
	tenant string
	uid    string
}

func (s *stubIssuer) Issue(tenantID, userID string, _ time.Time) (string, error) {
	s.tenant, s.uid = tenantID, userID
	return s.token, s.err
}

func activeUser(t *testing.T, password string) *user.User {
	t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("生成测试哈希失败: %v", err)
	}
	return &user.User{
		ID:           "user-1",
		TenantID:     testTenantID,
		Username:     "alice",
		PasswordHash: hash,
		Status:       user.StatusActive,
	}
}

func newLoginHandler(t *testing.T, store LoginStore, issuer TokenIssuer) *LoginHandler {
	t.Helper()
	return newLoginHandlerWithAudit(t, store, issuer, nil)
}

func newLoginHandlerWithAudit(t *testing.T, store LoginStore, issuer TokenIssuer,
	recorder audit.Recorder) *LoginHandler {
	t.Helper()
	handler, err := NewLoginHandler(store, issuer, testTTL, recorder)
	if err != nil {
		t.Fatalf("构造登录处理器失败: %v", err)
	}
	handler.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	return handler
}

func newLoginRequest(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
}

func TestLoginSuccess(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	issuer := &stubIssuer{token: "signed-token"}
	handler := newLoginHandler(t, store, issuer)

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"Alice","password":"`+testPassword+`"}`))

	if recorder.Code != http.StatusOK {
		t.Fatalf("登录应成功, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("登录响应必须禁止缓存, got %q", got)
	}
	var resp loginResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if resp.Token != "signed-token" || resp.TokenType != "Bearer" || resp.ExpiresIn != 3600 {
		t.Fatalf("响应字段不匹配: %+v", resp)
	}
	if issuer.tenant != testTenantID || issuer.uid != "user-1" {
		t.Fatalf("签发器应收到用户租户与 ID, got %q %q", issuer.tenant, issuer.uid)
	}
	if store.username != "alice" {
		t.Fatalf("登录用户名应规范化为小写, got %q", store.username)
	}
	if store.successHits != 1 {
		t.Fatalf("登录成功应清零失败状态，实际调用 %d 次", store.successHits)
	}
}

type stubTenantResolver struct {
	byID  map[string]*tenant.Tenant
	errID error
}

func (s *stubTenantResolver) GetByID(_ context.Context, id string) (*tenant.Tenant, error) {
	if s.errID != nil {
		return nil, s.errID
	}
	if found, ok := s.byID[id]; ok {
		return found, nil
	}
	return nil, tenant.ErrNotFound
}

func (s *stubTenantResolver) GetBySlug(context.Context, string) (*tenant.Tenant, error) {
	return nil, tenant.ErrNotFound
}

func (s *stubTenantResolver) Default(context.Context) (*tenant.Tenant, error) {
	return nil, tenant.ErrNotFound
}

func TestLoginRejectsInactiveTenantID(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})
	handler.WithTenantResolver(&stubTenantResolver{errID: tenant.ErrNotFound})

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, recorder, http.StatusUnauthorized, "invalid_credentials")
	if store.hits != 0 {
		t.Fatal("停用或未知组织不得继续查询用户")
	}
}

func TestLoginRejectsWrongPassword(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	issuer := &stubIssuer{token: "unused"}
	handler := newLoginHandler(t, store, issuer)

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"wrong-password"}`))

	assertLoginError(t, recorder, http.StatusUnauthorized, "invalid_credentials")
	if issuer.token != "unused" || issuer.tenant != "" {
		t.Fatal("凭据失败时不应签发令牌")
	}
	if store.failureHits != 1 {
		t.Fatalf("密码错误应记录一次失败，实际 %d", store.failureHits)
	}
}

func TestLoginRejectsLockedAccountWithoutVerifyingPassword(t *testing.T) {
	locked := activeUser(t, testPassword)
	until := time.Now().Add(time.Hour)
	locked.LockedUntil = &until
	store := &stubStore{u: locked}
	recorder := &stubRecorder{}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "unused"}, recorder)

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, response, http.StatusForbidden, "account_locked")
	if body := response.Body.String(); !strings.Contains(body, "分钟") || !strings.Contains(body, "才能恢复") || !strings.Contains(body, "自动解除") {
		t.Fatalf("锁定提示应说明恢复时间和自动解除: %s", body)
	}
	if store.hits != 1 || store.failureHits != 0 || store.successHits != 0 {
		t.Fatalf("锁定账号不得继续认证或改写计数: %+v", store)
	}
	if len(recorder.events) != 1 || recorder.events[0].Reason != "account_locked" {
		t.Fatalf("锁定拒绝应记录 account_locked 审计: %+v", recorder.events)
	}
}

func TestLoginLockedSuperAdminExplainsRecoveryWithoutSupport(t *testing.T) {
	locked := activeUser(t, testPassword)
	until := time.Now().Add(12 * time.Minute)
	locked.LockedUntil = &until
	store := &stubStore{u: locked, roles: map[string]bool{"admin": true}}
	handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, response, http.StatusForbidden, "account_locked")
	body := response.Body.String()
	if !strings.Contains(body, "超级管理员") || !strings.Contains(body, "无需联系客服或管理员") ||
		!strings.Contains(body, "其他仍可登录的超级管理员") || !strings.Contains(body, "才能恢复") {
		t.Fatalf("超级管理员临时锁定应说明无需联系客服以及提前解除方式: %s", body)
	}
	if strings.Contains(body, "联系客服。") {
		t.Fatalf("超级管理员锁定提示不得要求联系客服: %s", body)
	}
}

func TestLoginAdminLockedSuperAdminExplainsOtherSuperAdmin(t *testing.T) {
	locked := activeUser(t, testPassword)
	locked.Status = user.StatusLocked
	store := &stubStore{u: locked, roles: map[string]bool{"admin": true}}
	handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, response, http.StatusForbidden, "account_locked")
	body := response.Body.String()
	if !strings.Contains(body, "其他仍可登录的超级管理员") || !strings.Contains(body, "服务器上恢复") {
		t.Fatalf("超级管理员被管理员锁定时应说明由其他超级管理员或服务器恢复: %s", body)
	}
}

func TestLoginReturnsInternalErrorWhenFailureCannotBeRecorded(t *testing.T) {
	store := &stubStore{
		u:               activeUser(t, testPassword),
		loginFailureErr: errors.New("write failed"),
	}
	handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"wrong"}`))

	assertLoginError(t, response, http.StatusInternalServerError, "internal_error")
}

func TestLoginHidesUnknownUser(t *testing.T) {
	store := &stubStore{err: user.ErrNotFound}
	issuer := &stubIssuer{token: "unused"}
	handler := newLoginHandler(t, store, issuer)

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"ghost","password":"whatever"}`))

	assertLoginError(t, recorder, http.StatusUnauthorized, "invalid_credentials")
	if body := recorder.Body.String(); strings.Contains(body, "不存在") {
		t.Fatalf("错误信息不得泄露用户是否存在: %s", body)
	}
}

func TestLoginReturnsExplicitCodeAfterCorrectPassword(t *testing.T) {
	cases := []struct {
		status string
		code   string
	}{
		{"frozen", "account_frozen"},
		{"disabled", "account_disabled"},
		{"closing", "account_closing"},
		{"closed", "account_closed"},
		{"pending", "account_pending"},
		{"locked", "account_locked"},
	}
	for _, tc := range cases {
		t.Run(tc.status, func(t *testing.T) {
			inactive := activeUser(t, testPassword)
			inactive.Status = tc.status
			store := &stubStore{u: inactive}
			handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})

			recorder := httptest.NewRecorder()
			handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

			assertLoginError(t, recorder, http.StatusForbidden, tc.code)
			if store.failureHits != 0 || store.successHits != 0 {
				t.Fatalf("密码正确但状态不可登录时不得改写登录计数: %+v", store)
			}
		})
	}
}

func TestLoginRechecksUserBeforeIssuingToken(t *testing.T) {
	active := activeUser(t, testPassword)
	disabled := *active
	disabled.Status = "disabled"
	store := &stubStore{users: []*user.User{active, &disabled}}
	issuer := &stubIssuer{token: "unused"}
	handler := newLoginHandler(t, store, issuer)

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, recorder, http.StatusForbidden, "account_disabled")
	if store.hits != 2 {
		t.Fatalf("签发前必须重新查询用户，实际查询 %d 次", store.hits)
	}
	if issuer.tenant != "" {
		t.Fatal("复核时用户已停用，不得签发令牌")
	}
}

type toggledMFAReader struct {
	enabled bool
}

func (s toggledMFAReader) MFAEnabled(context.Context, string, string) (bool, error) {
	return s.enabled, nil
}

type stubChallengeIssuer struct {
	token string
}

func (s stubChallengeIssuer) Issue(string, string, string) (string, error) {
	return s.token, nil
}

func TestLoginRecheckRoutesNewlyEnabledMFAIntoChallenge(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	issuer := &stubIssuer{token: "must-not-issue"}
	handler := newLoginHandler(t, store, issuer).
		WithMFA(toggledMFAReader{enabled: true}, stubChallengeIssuer{token: "challenge-token"})

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), "challenge-token") {
		t.Fatalf("签发前发现 MFA 已开启应返回挑战票据，实际 %d: %s", recorder.Code, recorder.Body.String())
	}
	if store.hits != 2 {
		t.Fatalf("进入 MFA 分支前必须重新查询用户，实际查询 %d 次", store.hits)
	}
	if issuer.tenant != "" {
		t.Fatal("MFA 已开启时不得签发访问令牌")
	}
	if store.successHits != 1 {
		t.Fatalf("进入 MFA 挑战前应清零密码失败计数，实际 %d", store.successHits)
	}
}

func TestLoginRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"非法 JSON", `{"tenant_id":`},
		{"租户非 UUID", `{"tenant_id":"tenant-a","username":"alice","password":"x"}`},
		{"用户名空白", `{"tenant_id":"` + testTenantID + `","username":"   ","password":"x"}`},
		{"密码为空", `{"tenant_id":"` + testTenantID + `","username":"alice","password":""}`},
		{"密码超长", `{"tenant_id":"` + testTenantID + `","username":"alice","password":"` + strings.Repeat("p", maxPasswordLength+1) + `"}`},
	}
	for _, tc := range cases {
		store := &stubStore{}
		handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})

		recorder := httptest.NewRecorder()
		handler.Login(recorder, newLoginRequest(tc.body))

		assertLoginError(t, recorder, http.StatusBadRequest, "invalid_request")
		if store.hits != 0 {
			t.Fatalf("%s: 参数非法时不应查询用户", tc.name)
		}
	}
}

func TestLoginRejectsOversizedBody(t *testing.T) {
	store := &stubStore{}
	handler := newLoginHandler(t, store, &stubIssuer{token: "unused"})
	body := `{"tenant_id":"` + testTenantID + `","username":"alice","password":"` +
		strings.Repeat("p", maxLoginBodyBytes) + `"}`

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(body))

	assertLoginError(t, recorder, http.StatusBadRequest, "invalid_request")
}

func TestLoginReturnsInternalErrorOnStoreFailure(t *testing.T) {
	handler := newLoginHandler(t, &stubStore{err: errors.New("connection reset")}, &stubIssuer{token: "unused"})

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"x"}`))

	assertLoginError(t, recorder, http.StatusInternalServerError, "internal_error")
}

func TestLoginReturnsInternalErrorOnIssueFailure(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	handler := newLoginHandler(t, store, &stubIssuer{err: errors.New("sign failed")})

	recorder := httptest.NewRecorder()
	handler.Login(recorder, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	assertLoginError(t, recorder, http.StatusInternalServerError, "internal_error")
}

func TestNewLoginHandlerValidatesDependencies(t *testing.T) {
	if _, err := NewLoginHandler(nil, &stubIssuer{}, testTTL, nil); err == nil {
		t.Fatal("缺少存储应构造失败")
	}
	if _, err := NewLoginHandler(&stubStore{}, nil, testTTL, nil); err == nil {
		t.Fatal("缺少签发器应构造失败")
	}
	if _, err := NewLoginHandler(&stubStore{}, &stubIssuer{}, 0, nil); err == nil {
		t.Fatal("TTL 为 0 应构造失败")
	}
}

type stubRecorder struct {
	events []audit.Event
	err    error
}

func (s *stubRecorder) Record(_ context.Context, e audit.Event) error {
	s.events = append(s.events, e)
	return s.err
}

func TestLoginWritesSuccessAudit(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	recorder := &stubRecorder{}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "t"}, recorder)

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	if response.Code != http.StatusOK {
		t.Fatalf("登录应成功, got %d", response.Code)
	}
	if len(recorder.events) != 1 {
		t.Fatalf("应写入 1 条审计, got %d", len(recorder.events))
	}
	event := recorder.events[0]
	if event.Action != audit.ActionLogin || event.Resource != audit.ResourceSession {
		t.Fatalf("审计动作不匹配: %+v", event)
	}
	if event.TenantID != testTenantID || event.UserID != "user-1" {
		t.Fatalf("审计主体不匹配: %+v", event)
	}
	if event.Result != audit.ResultSuccess || event.Reason != "" {
		t.Fatalf("成功审计结果不匹配: %+v", event)
	}
	if event.ClientIP == "" {
		t.Fatal("审计应记录客户端地址")
	}
}

func TestLoginWritesFailureAudit(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	recorder := &stubRecorder{}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "unused"}, recorder)

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"wrong-password"}`))

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("错误密码应返回 401, got %d", response.Code)
	}
	if len(recorder.events) != 1 {
		t.Fatalf("应写入 1 条审计, got %d", len(recorder.events))
	}
	event := recorder.events[0]
	if event.Result != audit.ResultFailure || event.Reason != "invalid_credentials" {
		t.Fatalf("失败审计结果不匹配: %+v", event)
	}
	if event.UserID != "" {
		t.Fatalf("凭据失败时不得记录用户标识: %+v", event)
	}
	if event.Detail != "用户 alice 的密码错误" {
		t.Fatalf("密码错误通知应写明具体原因: %+v", event)
	}
}

func TestLoginWritesAuditForUnknownUser(t *testing.T) {
	store := &stubStore{err: user.ErrNotFound}
	recorder := &stubRecorder{}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "unused"}, recorder)

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"ghost","password":"whatever"}`))

	if len(recorder.events) != 1 || recorder.events[0].Result != audit.ResultFailure {
		t.Fatalf("用户不存在也应写入失败审计: %+v", recorder.events)
	}
	if recorder.events[0].Detail != "无效的用户名：ghost 不存在" || recorder.events[0].Username != "ghost" {
		t.Fatalf("未知用户通知应写明无效的用户名: %+v", recorder.events[0])
	}
}

func TestLoginAuditFailureDoesNotBreakResponse(t *testing.T) {
	store := &stubStore{u: activeUser(t, testPassword)}
	recorder := &stubRecorder{err: errors.New("审计库不可用")}
	handler := newLoginHandlerWithAudit(t, store, &stubIssuer{token: "t"}, recorder)

	response := httptest.NewRecorder()
	handler.Login(response, newLoginRequest(`{"tenant_id":"`+testTenantID+`","username":"alice","password":"`+testPassword+`"}`))

	if response.Code != http.StatusOK {
		t.Fatalf("审计失败不得阻断登录, got %d", response.Code)
	}
}

func assertLoginError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("状态码应为 %d, got %d: %s", status, recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type 不匹配: %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v", err)
	}
	if body["code"] != code {
		t.Fatalf("错误码应为 %q, got %q", code, body["code"])
	}
}
