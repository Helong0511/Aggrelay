package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/rbac"
	"aggrelay/internal/user"
	"aggrelay/internal/userx"
)

// fakeExtensionStore 是可观测的用户扩展存储替身，不连接真实数据库。
// 事务一致性由 internal/userx/store_test.go 用 sqlmock 覆盖。
type fakeExtensionStore struct {
	setErr       error
	confirmErr   error
	lastEnabled  *bool
	lastIdentity userx.ExternalIdentityInput
	lastSubject  userx.ExtensionsInput
}

func (f *fakeExtensionStore) Catalog(context.Context) (*userx.Catalog, error) {
	return &userx.Catalog{SubjectTypes: userx.SubjectTypes(), PlatformRoles: userx.PlatformRoles()}, nil
}
func (f *fakeExtensionStore) GetExtensions(context.Context, string, string) (*userx.UserExtensions, error) {
	return &userx.UserExtensions{}, nil
}
func (f *fakeExtensionStore) SetExtensions(_ context.Context, _, _ string,
	in userx.ExtensionsInput, _ rbac.Change) (*userx.UserExtensions, error) {
	f.lastSubject = in
	return &userx.UserExtensions{SubjectType: in.SubjectType}, f.setErr
}
func (f *fakeExtensionStore) GetMFA(context.Context, string, string) (*userx.MFAStatus, error) {
	return &userx.MFAStatus{}, nil
}
func (f *fakeExtensionStore) GenerateTOTP(context.Context, string, string, string, rbac.Change) (*userx.TOTPProvision, error) {
	return &userx.TOTPProvision{Secret: "JBSWY3DPEHPK3PXP"}, nil
}
func (f *fakeExtensionStore) ConfirmTOTP(context.Context, string, string, string,
	time.Time, rbac.Change) (*userx.MFAStatus, error) {
	return &userx.MFAStatus{Enabled: true}, f.confirmErr
}
func (f *fakeExtensionStore) VerifyMFA(context.Context, string, string, string, string,
	time.Time, rbac.Change) (*userx.MFAStatus, error) {
	return &userx.MFAStatus{Enabled: true}, nil
}
func (f *fakeExtensionStore) SetMFAEnabled(_ context.Context, _, _ string, enabled bool,
	_, _ string, _ time.Time, _ rbac.Change) (*userx.MFAStatus, error) {
	f.lastEnabled = &enabled
	return &userx.MFAStatus{Enabled: enabled}, nil
}
func (f *fakeExtensionStore) ResetMFA(context.Context, string, string, rbac.Change) error {
	return nil
}
func (f *fakeExtensionStore) RevealSecurity(context.Context, string, string, string) (*userx.SecurityMaterial, error) {
	return &userx.SecurityMaterial{PasswordSet: true, RecoveryCodesNote: "hashed"}, nil
}
func (f *fakeExtensionStore) RegenerateRecoveryCodes(context.Context, string, string, rbac.Change) ([]string, error) {
	return []string{"AAA", "BBB"}, nil
}
func (f *fakeExtensionStore) MFAEnabled(context.Context, string, string) (bool, error) {
	return false, nil
}
func (f *fakeExtensionStore) VerifyLoginMFA(context.Context, string, string, string,
	string, string, time.Time) error {
	return nil
}
func (f *fakeExtensionStore) ListExternalIdentities(context.Context, string, string) ([]userx.ExternalIdentity, error) {
	return []userx.ExternalIdentity{}, nil
}
func (f *fakeExtensionStore) CreateExternalIdentity(_ context.Context, _, _ string,
	in userx.ExternalIdentityInput, _ rbac.Change) (*userx.ExternalIdentity, error) {
	f.lastIdentity = in
	return &userx.ExternalIdentity{Provider: in.Provider}, nil
}
func (f *fakeExtensionStore) UpdateExternalIdentity(context.Context, string, string, string,
	userx.ExternalIdentityInput, rbac.Change) (*userx.ExternalIdentity, error) {
	return &userx.ExternalIdentity{}, nil
}
func (f *fakeExtensionStore) DeleteExternalIdentity(context.Context, string, string, string, rbac.Change) error {
	return nil
}

type stubExtensionVerifier struct{}

func (stubExtensionVerifier) Verify(string, time.Time) (*auth.Claims, error) {
	return &auth.Claims{TenantID: testTenantID, UserID: testAdminID, Username: "admin"}, nil
}

func withClaims(next http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubExtensionVerifier{})(next)
}

func newExtensionHandler(t *testing.T, store *fakeExtensionStore) *ExtensionHandler {
	t.Helper()
	h, err := NewExtensionHandler(store, "Aggrelay")
	if err != nil {
		t.Fatalf("构造用户扩展处理器失败: %v", err)
	}
	return h
}

func TestExtensionRequiresAuthentication(t *testing.T) {
	h := newExtensionHandler(t, &fakeExtensionStore{})
	w := httptest.NewRecorder()
	h.Catalog(w, httptest.NewRequest(http.MethodGet, "/api/v1/user-extensions/catalog", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未认证应返回 401, got=%d", w.Code)
	}
}

func TestExtensionValidationMatrix(t *testing.T) {
	cases := []struct {
		name     string
		handler  func(*ExtensionHandler) http.HandlerFunc
		method   string
		path     string
		body     string
		vars     map[string]string
		store    *fakeExtensionStore
		wantCode int
	}{
		{
			name: "非法用户 UUID", handler: func(h *ExtensionHandler) http.HandlerFunc { return h.SetExtensions },
			method: http.MethodPut, path: "/api/v1/users/nope/extensions", body: `{"subject_type":"agent"}`,
			vars: map[string]string{"id": "not-a-uuid"}, wantCode: http.StatusBadRequest,
		},
		{
			name: "首次验证缺少验证码", handler: func(h *ExtensionHandler) http.HandlerFunc { return h.ConfirmTOTP },
			method: http.MethodPost, path: "/api/v1/users/x/mfa/totp/confirm", body: `{}`,
			vars: map[string]string{"id": testTargetUserID}, wantCode: http.StatusBadRequest,
		},
		{
			name: "开关缺少验证码", handler: func(h *ExtensionHandler) http.HandlerFunc { return h.SetMFAEnabled },
			method: http.MethodPut, path: "/api/v1/users/x/mfa", body: `{"enabled":true}`,
			vars: map[string]string{"id": testTargetUserID}, wantCode: http.StatusBadRequest,
		},
		{
			name: "非法外部账号标识", handler: func(h *ExtensionHandler) http.HandlerFunc { return h.UpdateExternalIdentity },
			method: http.MethodPut, path: "/api/v1/users/x/external-identities/nope", body: `{"status":"active"}`,
			vars: map[string]string{"id": testTargetUserID, "identity_id": "nope"}, wantCode: http.StatusBadRequest,
		},
		{
			name: "验证码错误映射", handler: func(h *ExtensionHandler) http.HandlerFunc { return h.ConfirmTOTP },
			method: http.MethodPost, path: "/api/v1/users/x/mfa/totp/confirm", body: `{"code":"000000"}`,
			vars: map[string]string{"id": testTargetUserID}, wantCode: http.StatusBadRequest,
			store: &fakeExtensionStore{confirmErr: userx.ErrInvalidCode},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := tc.store
			if store == nil {
				store = &fakeExtensionStore{}
			}
			h := newExtensionHandler(t, store)
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			r.Header.Set("Authorization", "Bearer test-token")
			r = pathvar.WithVars(r, tc.vars)
			w := httptest.NewRecorder()
			withClaims(tc.handler(h))(w, r)
			if w.Code != tc.wantCode {
				t.Fatalf("期望 %d，实际 %d: %s", tc.wantCode, w.Code, w.Body.String())
			}
		})
	}
}

func TestExtensionHappyPaths(t *testing.T) {
	store := &fakeExtensionStore{}
	h := newExtensionHandler(t, store)
	put := func(handler http.HandlerFunc, method, path, body string, vars map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer test-token")
		r = pathvar.WithVars(r, vars)
		w := httptest.NewRecorder()
		withClaims(handler)(w, r)
		return w
	}
	vars := map[string]string{"id": testTargetUserID}
	if w := put(h.SetExtensions, http.MethodPut, "/api/v1/users/x/extensions",
		`{"subject_type":"downstream","profile":{"tier":"gold"}}`, vars); w.Code != http.StatusOK {
		t.Fatalf("设置主体类型失败: %d %s", w.Code, w.Body.String())
	}
	if store.lastSubject.SubjectType != "downstream" || store.lastSubject.Profile["tier"] != "gold" {
		t.Fatalf("主体类型与扩展属性未透传: %+v", store.lastSubject)
	}
	if w := put(h.GenerateTOTP, http.MethodPost, "/api/v1/users/x/mfa/totp", `{}`, vars); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), "provisioning_uri") {
		t.Fatalf("生成密钥响应异常: %d %s", w.Code, w.Body.String())
	}
	if w := put(h.SetMFAEnabled, http.MethodPut, "/api/v1/users/x/mfa",
		`{"enabled":true,"code":"123456"}`, vars); w.Code != http.StatusOK || store.lastEnabled == nil || !*store.lastEnabled {
		t.Fatalf("开启开关失败: %d %s", w.Code, w.Body.String())
	}
	identityVars := map[string]string{"id": testTargetUserID}
	if w := put(h.CreateExternalIdentity, http.MethodPost, "/api/v1/users/x/external-identities",
		`{"provider":"github","provider_user_id":"octocat","email":"octo@example.com"}`, identityVars); w.Code != http.StatusCreated {
		t.Fatalf("登记第三方账号失败: %d %s", w.Code, w.Body.String())
	}
	if store.lastIdentity.Provider != "github" || store.lastIdentity.ProviderUserID != "octocat" {
		t.Fatalf("外部身份未透传: %+v", store.lastIdentity)
	}
}

func TestMFAChallengeRejectsInvalidTicket(t *testing.T) {
	tickets, err := userx.NewTicketManager(strings.Repeat("z", 40))
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewMFAChallengeHandler(&fakeExtensionStore{}, tickets, &stubIssuer{token: "signed"},
		time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/mfa/challenge",
		strings.NewReader(`{"challenge_token":"forged","code":"123456"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Fatalf("伪造票据必须以统一凭据错误拒绝: %d %s", w.Code, w.Body.String())
	}
}

type stubUserFinder struct {
	user *user.User
	err  error
}

func (s stubUserFinder) FindByID(context.Context, string, string) (*user.User, error) {
	return s.user, s.err
}

func TestMFAChallengeRechecksActiveUserBeforeToken(t *testing.T) {
	tickets, err := userx.NewTicketManager(strings.Repeat("z", 40))
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := tickets.Issue(testTenantID, testTargetUserID, "alice")
	if err != nil {
		t.Fatal(err)
	}
	issuer := &stubIssuer{token: "must-not-issue"}
	h, err := NewMFAChallengeHandler(&fakeExtensionStore{}, tickets, issuer, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	h.WithUsers(stubUserFinder{user: &user.User{
		ID: testTargetUserID, TenantID: testTenantID, Username: "alice", Status: "disabled",
	}})

	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/mfa/challenge",
		strings.NewReader(`{"challenge_token":"`+ticket+`","code":"123456"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Fatalf("MFA 验证后用户已停用必须拒绝登录: %d %s", w.Code, w.Body.String())
	}
	if issuer.tenant != "" {
		t.Fatal("用户不可用时不得签发访问令牌")
	}
}
