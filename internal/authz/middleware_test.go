package authz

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
)

type fixedVerifier struct {
	claims *auth.Claims
	err    error
}

func (f fixedVerifier) Verify(string, time.Time) (*auth.Claims, error) {
	return f.claims, f.err
}

type stubAuthorizer struct {
	allowed bool
	err     error
	tenant  string
	user    string
}

func (s *stubAuthorizer) Authorize(_ context.Context, tenantID, userID, _, _ string) (bool, error) {
	s.tenant, s.user = tenantID, userID
	return s.allowed, s.err
}

func TestRequirePermissionWithoutClaims(t *testing.T) {
	called := false
	handler := RequirePermission(&stubAuthorizer{}, nil, objUser, "GET")(func(http.ResponseWriter, *http.Request) {
		called = true
	})

	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, objUser, nil))

	if called {
		t.Fatal("缺少认证声明时不应调用下游处理函数")
	}
	assertAuthzError(t, recorder, http.StatusUnauthorized, "unauthorized")
	if got := recorder.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("401 应设置 WWW-Authenticate: Bearer, got %q", got)
	}
}

func TestRequirePermissionForbidden(t *testing.T) {
	authorizer := &stubAuthorizer{allowed: false}
	called := false
	handler := chain(validClaims(), authorizer, func(http.ResponseWriter, *http.Request) {
		called = true
	})

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	if called {
		t.Fatal("无权限时不应调用下游处理函数")
	}
	assertAuthzError(t, recorder, http.StatusForbidden, "forbidden")
	if authorizer.tenant != tenantA || authorizer.user != userOne {
		t.Fatalf("授权器应收到声明中的租户与用户, got tenant=%q user=%q", authorizer.tenant, authorizer.user)
	}
}

func TestRequirePermissionAllowed(t *testing.T) {
	authorizer := &stubAuthorizer{allowed: true}
	called := false
	handler := chain(validClaims(), authorizer, func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	if !called {
		t.Fatal("有权限时应调用下游处理函数")
	}
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("应透传下游状态码, got %d", recorder.Code)
	}
}

func TestRequirePermissionAuthorizerError(t *testing.T) {
	authorizer := &stubAuthorizer{err: errors.New("策略引擎异常")}
	called := false
	handler := chain(validClaims(), authorizer, func(http.ResponseWriter, *http.Request) {
		called = true
	})

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	if called {
		t.Fatal("授权判定异常时不应调用下游处理函数")
	}
	assertAuthzError(t, recorder, http.StatusInternalServerError, "internal_error")
}

func TestChainRejectsUnverifiedToken(t *testing.T) {
	next := func(http.ResponseWriter, *http.Request) {}
	handler := auth.RequireAuth(fixedVerifier{err: errors.New("签名不匹配")})(
		RequirePermission(&stubAuthorizer{allowed: true}, nil, objUser, "GET")(next))

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	assertAuthzError(t, recorder, http.StatusUnauthorized, "unauthorized")
}

func TestEnforcerThroughMiddleware(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}

	called := false
	handler := chain(validClaims(), enforcer, func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())
	if !called || recorder.Code != http.StatusOK {
		t.Fatalf("已授权请求应放行, called=%v status=%d", called, recorder.Code)
	}

	// 另一租户的同名用户使用同一令牌租户改为 tenant-b 后必须被拒绝。
	otherTenant := &auth.Claims{TenantID: tenantB, UserID: userOne}
	handler = chain(otherTenant, enforcer, func(http.ResponseWriter, *http.Request) {
		t.Fatal("跨租户请求不应放行")
	})
	recorder = httptest.NewRecorder()
	handler(recorder, authenticatedRequest())
	assertAuthzError(t, recorder, http.StatusForbidden, "forbidden")
}

type stubAuditRecorder struct {
	events []audit.Event
	err    error
}

func (s *stubAuditRecorder) Record(_ context.Context, e audit.Event) error {
	s.events = append(s.events, e)
	return s.err
}

func TestRequirePermissionForbiddenWritesAudit(t *testing.T) {
	auditRecorder := &stubAuditRecorder{}
	handler := auth.RequireAuth(fixedVerifier{claims: validClaims()})(
		RequirePermission(&stubAuthorizer{allowed: false}, auditRecorder, objUser, "GET")(
			func(http.ResponseWriter, *http.Request) {
				t.Fatal("无权限请求不应放行")
			}))

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	assertAuthzError(t, recorder, http.StatusForbidden, "forbidden")
	if len(auditRecorder.events) != 1 {
		t.Fatalf("授权拒绝应写入 1 条审计，实际 %d", len(auditRecorder.events))
	}
	event := auditRecorder.events[0]
	if event.TenantID != tenantA || event.UserID != userOne ||
		event.Action != audit.ActionAuthzDeny || event.Resource != audit.ResourceAuthz ||
		event.Result != audit.ResultFailure {
		t.Fatalf("审计事件不匹配: %+v", event)
	}
	if !strings.Contains(event.Reason, objUser) || !strings.Contains(event.Reason, "GET") {
		t.Fatalf("审计原因应包含对象与动作，实际 %q", event.Reason)
	}
}

func TestRequirePermissionAuditFailureKeepsForbidden(t *testing.T) {
	handler := auth.RequireAuth(fixedVerifier{claims: validClaims()})(
		RequirePermission(&stubAuthorizer{allowed: false},
			&stubAuditRecorder{err: errors.New("audit down")}, objUser, "GET")(
			func(http.ResponseWriter, *http.Request) {
				t.Fatal("无权限请求不应放行")
			}))

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	assertAuthzError(t, recorder, http.StatusForbidden, "forbidden")
}

func TestRequirePermissionAllowedDoesNotAudit(t *testing.T) {
	auditRecorder := &stubAuditRecorder{}
	handler := auth.RequireAuth(fixedVerifier{claims: validClaims()})(
		RequirePermission(&stubAuthorizer{allowed: true}, auditRecorder, objUser, "GET")(
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	recorder := httptest.NewRecorder()
	handler(recorder, authenticatedRequest())

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("应放行已授权请求，实际 %d", recorder.Code)
	}
	if len(auditRecorder.events) != 0 {
		t.Fatalf("放行请求不应写拒绝审计，实际 %+v", auditRecorder.events)
	}
}

func chain(claims *auth.Claims, authorizer Authorizer, next http.HandlerFunc) http.HandlerFunc {
	return auth.RequireAuth(fixedVerifier{claims: claims})(
		RequirePermission(authorizer, nil, objUser, "GET")(next))
}

func validClaims() *auth.Claims {
	return &auth.Claims{TenantID: tenantA, UserID: userOne}
}

func authenticatedRequest() *http.Request {
	request := httptest.NewRequest(http.MethodGet, objUser, nil)
	request.Header.Set("Authorization", "Bearer token")
	return request
}

func assertAuthzError(t *testing.T, recorder *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("状态码应为 %d, got %d", status, recorder.Code)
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
