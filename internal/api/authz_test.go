package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
)

const testTargetUserID = "33333333-3333-3333-3333-333333333333"

type stubAuthzManager struct {
	calls []string
	err   error
}

func (s *stubAuthzManager) GrantRole(tenantID, userID, role string) error {
	s.calls = append(s.calls, "grant-role:"+tenantID+":"+userID+":"+role)
	return s.err
}

func (s *stubAuthzManager) RevokeRole(tenantID, userID, role string) error {
	s.calls = append(s.calls, "revoke-role:"+tenantID+":"+userID+":"+role)
	return s.err
}

func (s *stubAuthzManager) GrantPermission(tenantID, role, obj, act string) error {
	s.calls = append(s.calls, "grant-permission:"+tenantID+":"+role+":"+obj+":"+act)
	return s.err
}

func (s *stubAuthzManager) RevokePermission(tenantID, role, obj, act string) error {
	s.calls = append(s.calls, "revoke-permission:"+tenantID+":"+role+":"+obj+":"+act)
	return s.err
}

func newAuthzHandler(t *testing.T, manager AuthzManager, recorder audit.Recorder) *AuthzHandler {
	t.Helper()
	handler, err := NewAuthzHandler(manager, recorder)
	if err != nil {
		t.Fatalf("构造授权管理处理器失败: %v", err)
	}
	return handler
}

func authzRequest(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/authz", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	return r
}

func withAuth(h http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(stubVerifier{claims: &auth.Claims{
		TenantID: testTenantID,
		UserID:   testAdminID,
	}})(h)
}

func TestAuthzChangesSucceed(t *testing.T) {
	cases := []struct {
		name    string
		handler func(*AuthzHandler) http.HandlerFunc
		body    string
		call    string
		action  string
	}{
		{
			name:    "绑定角色",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantRole },
			// 请求体中的 tenant_id 必须被忽略，租户只取令牌声明；角色仅允许内置角色。
			body:   `{"user_id":"` + testTargetUserID + `","role":" Admin ","tenant_id":"00000000-0000-0000-0000-000000000000"}`,
			call:   "grant-role:" + testTenantID + ":" + testTargetUserID + ":admin",
			action: audit.ActionRoleGrant,
		},
		{
			name:    "解绑角色",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.RevokeRole },
			body:    `{"user_id":"` + testTargetUserID + `","role":"admin"}`,
			call:    "revoke-role:" + testTenantID + ":" + testTargetUserID + ":admin",
			action:  audit.ActionRoleRevoke,
		},
		{
			name:    "授予权限",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantPermission },
			body:    `{"role":"admin","object":"/api/v1/users","action":"POST"}`,
			call:    "grant-permission:" + testTenantID + ":admin:/api/v1/users:POST",
			action:  audit.ActionPermissionGrant,
		},
		{
			name:    "撤销权限",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.RevokePermission },
			body:    `{"role":"admin","object":"/api/v1/users/:id","action":"DELETE"}`,
			call:    "revoke-permission:" + testTenantID + ":admin:/api/v1/users/:id:DELETE",
			action:  audit.ActionPermissionRevoke,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager := &stubAuthzManager{}
			recorder := &stubRecorder{}
			handler := newAuthzHandler(t, manager, recorder)

			rec := httptest.NewRecorder()
			withAuth(tc.handler(handler))(rec, authzRequest(tc.body))

			if rec.Code != http.StatusNoContent {
				t.Fatalf("成功变更应返回 204，实际 %d: %s", rec.Code, rec.Body.String())
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("授权变更响应必须禁止缓存")
			}
			if len(manager.calls) != 1 || manager.calls[0] != tc.call {
				t.Fatalf("授权变更调用不匹配: %v", manager.calls)
			}
			if len(recorder.events) != 1 {
				t.Fatalf("应写入 1 条审计，实际 %d", len(recorder.events))
			}
			event := recorder.events[0]
			if event.Action != tc.action || event.Resource != audit.ResourceAuthz ||
				event.Result != audit.ResultSuccess || event.TenantID != testTenantID ||
				event.UserID != testAdminID {
				t.Fatalf("审计事件不匹配: %+v", event)
			}
		})
	}
}

func TestAuthzRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name    string
		handler func(*AuthzHandler) http.HandlerFunc
		body    string
	}{
		{
			name:    "非法 JSON",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantRole },
			body:    `{"user_id":`,
		},
		{
			name:    "用户标识非 UUID",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantRole },
			body:    `{"user_id":"not-a-uuid","role":"admin"}`,
		},
		{
			name:    "角色为空",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantRole },
			body:    `{"user_id":"` + testTargetUserID + `","role":"  "}`,
		},
		{
			name:    "角色含中文",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantRole },
			body:    `{"user_id":"` + testTargetUserID + `","role":"管理员"}`,
		},
		{
			name:    "权限角色非法",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantPermission },
			body:    `{"role":"a b","object":"/api/v1/users","action":"POST"}`,
		},
		{
			name:    "对象缺少斜杠",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.GrantPermission },
			body:    `{"role":"admin","object":"api/v1/users","action":"POST"}`,
		},
		{
			name:    "动作为空",
			handler: func(h *AuthzHandler) http.HandlerFunc { return h.RevokePermission },
			body:    `{"role":"admin","object":"/api/v1/users","action":""}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager := &stubAuthzManager{}
			handler := newAuthzHandler(t, manager, nil)

			rec := httptest.NewRecorder()
			withAuth(tc.handler(handler))(rec, authzRequest(tc.body))

			assertLoginError(t, rec, http.StatusBadRequest, "invalid_request")
			if len(manager.calls) != 0 {
				t.Fatalf("非法输入不得调用授权变更: %v", manager.calls)
			}
		})
	}
}

func TestAuthzReturns500OnManagerError(t *testing.T) {
	manager := &stubAuthzManager{err: errors.New("connection reset")}
	recorder := &stubRecorder{}
	handler := newAuthzHandler(t, manager, recorder)

	rec := httptest.NewRecorder()
	withAuth(handler.GrantRole)(rec, authzRequest(
		`{"user_id":"`+testTargetUserID+`","role":"admin"}`))

	assertLoginError(t, rec, http.StatusInternalServerError, "internal_error")
	if len(recorder.events) != 1 || recorder.events[0].Result != audit.ResultFailure ||
		recorder.events[0].Action != audit.ActionRoleGrant {
		t.Fatalf("持久化失败应写入失败审计，实际 %+v", recorder.events)
	}
}

func TestAuthzRequiresAuthentication(t *testing.T) {
	handler := newAuthzHandler(t, &stubAuthzManager{}, nil)

	rec := httptest.NewRecorder()
	handler.GrantRole(rec, httptest.NewRequest(http.MethodPost, "/api/v1/authz",
		strings.NewReader(`{"user_id":"`+testTargetUserID+`","role":"admin"}`)))

	assertLoginError(t, rec, http.StatusUnauthorized, "unauthorized")
}

func TestAuthzAuditFailureDoesNotBlock(t *testing.T) {
	manager := &stubAuthzManager{}
	handler := newAuthzHandler(t, manager, &stubRecorder{err: errors.New("audit down")})

	rec := httptest.NewRecorder()
	withAuth(handler.GrantPermission)(rec, authzRequest(
		`{"role":"admin","object":"/api/v1/users","action":"POST"}`))

	if rec.Code != http.StatusNoContent {
		t.Fatalf("审计失败不应阻断授权变更，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(manager.calls) != 1 {
		t.Fatalf("授权变更应执行一次，实际 %v", manager.calls)
	}
}
