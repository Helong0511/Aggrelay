package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aggrelay/internal/audit"
)

type stubVerifier struct {
	claims *Claims
	err    error
	raw    string
}

type stubSessionChecker struct {
	err   error
	calls int
	sev   int64
}

func (s *stubSessionChecker) Check(_ context.Context, _, _ string, sev int64) error {
	s.calls++
	s.sev = sev
	return s.err
}

func (s *stubVerifier) Verify(raw string, _ time.Time) (*Claims, error) {
	s.raw = raw
	return s.claims, s.err
}

func TestRequireAuthRejectsMissingHeader(t *testing.T) {
	verifier := &stubVerifier{}
	called := false
	handler := RequireAuth(verifier)(func(http.ResponseWriter, *http.Request) {
		called = true
	})

	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, "/private", nil))

	if called {
		t.Fatal("缺少 Authorization 时不应调用下游处理函数")
	}
	assertUnauthorized(t, recorder)
	if verifier.raw != "" {
		t.Fatalf("缺少 Authorization 时不应调用校验器, got %q", verifier.raw)
	}
}

func TestRequireAuthRejectsNonBearerScheme(t *testing.T) {
	cases := []string{
		"Basic dXNlcjpwYXNz",
		"Token abc",
		"Bearer",
		"Bearer    ",
	}
	for _, header := range cases {
		verifier := &stubVerifier{}
		called := false
		handler := RequireAuth(verifier)(func(http.ResponseWriter, *http.Request) {
			called = true
		})

		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "/private", nil)
		request.Header.Set("Authorization", header)
		handler(recorder, request)

		if called {
			t.Fatalf("非 Bearer 令牌 %q 不应调用下游处理函数", header)
		}
		assertUnauthorized(t, recorder)
		if verifier.raw != "" {
			t.Fatalf("非 Bearer 令牌 %q 不应调用校验器", header)
		}
	}
}

func TestRequireAuthRejectsVerifierError(t *testing.T) {
	verifier := &stubVerifier{err: errors.New("签名不匹配")}
	called := false
	handler := RequireAuth(verifier)(func(http.ResponseWriter, *http.Request) {
		called = true
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.Header.Set("Authorization", "Bearer bad-token")
	handler(recorder, request)

	if called {
		t.Fatal("校验失败时不应调用下游处理函数")
	}
	assertUnauthorized(t, recorder)
	if verifier.raw != "bad-token" {
		t.Fatalf("应把去掉前缀的令牌交给校验器, got %q", verifier.raw)
	}
}

func TestRequireAuthInjectsClaims(t *testing.T) {
	expected := &Claims{TenantID: "tenant-1", UserID: "user-1"}
	verifier := &stubVerifier{claims: expected}

	var got *Claims
	var ok bool
	handler := RequireAuth(verifier)(func(_ http.ResponseWriter, r *http.Request) {
		got, ok = ClaimsFromContext(r.Context())
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.Header.Set("Authorization", "bearer   token-value  ")
	handler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("合法令牌应放行, got status %d", recorder.Code)
	}
	if !ok || got == nil {
		t.Fatal("上下文缺少令牌声明")
	}
	if got.TenantID != expected.TenantID || got.UserID != expected.UserID {
		t.Fatalf("声明不匹配: got %+v", got)
	}
	if verifier.raw != "token-value" {
		t.Fatalf("令牌应去除首尾空白, got %q", verifier.raw)
	}
}

func TestClaimsFromContextWithoutValue(t *testing.T) {
	if claims, ok := ClaimsFromContext(httptest.NewRequest(http.MethodGet, "/", nil).Context()); ok || claims != nil {
		t.Fatal("空上下文不应返回声明")
	}
}

type stubSecurityRecorder struct {
	events []audit.SecurityEvent
	err    error
}

func (s *stubSecurityRecorder) RecordSecurity(_ context.Context, event audit.SecurityEvent) error {
	s.events = append(s.events, event)
	return s.err
}

func TestRequireAuthRecordsMissingBearerEvent(t *testing.T) {
	recorder := &stubSecurityRecorder{}
	handler := RequireAuthWithEvents(&stubVerifier{}, recorder)(func(http.ResponseWriter, *http.Request) {
		t.Fatal("认证失败时不应调用下游处理函数")
	})

	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.RemoteAddr = "198.51.100.20:5000"
	request.Header.Set("User-Agent", "agent")
	handler(rec, request)

	assertUnauthorized(t, rec)
	if len(recorder.events) != 1 {
		t.Fatalf("认证失败应写一条安全事件，实际 %d 条", len(recorder.events))
	}
	event := recorder.events[0]
	if event.EventType != audit.EventAuthFailure {
		t.Fatalf("事件类型期望 %q，实际 %q", audit.EventAuthFailure, event.EventType)
	}
	if event.Reason != "missing_bearer" {
		t.Fatalf("原因码期望 missing_bearer，实际 %q", event.Reason)
	}
	if event.Method != http.MethodGet || event.Route != "/private" {
		t.Fatalf("请求信息不匹配: %+v", event)
	}
	if event.ClientIP != "198.51.100.20" {
		t.Fatalf("客户端地址期望 198.51.100.20，实际 %q", event.ClientIP)
	}
	if event.UserAgent != "agent" {
		t.Fatalf("User-Agent 不匹配: %q", event.UserAgent)
	}
	if event.TenantID != "" || event.UserID != "" {
		t.Fatalf("认证失败事件不应带租户或用户: %+v", event)
	}
}

func TestRequireAuthRecordsInvalidTokenEvent(t *testing.T) {
	recorder := &stubSecurityRecorder{}
	handler := RequireAuthWithEvents(&stubVerifier{err: errors.New("签名不匹配")}, recorder)(
		func(http.ResponseWriter, *http.Request) {
			t.Fatal("校验失败时不应调用下游处理函数")
		})

	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.Header.Set("Authorization", "Bearer bad-token")
	handler(rec, request)

	assertUnauthorized(t, rec)
	if len(recorder.events) != 1 {
		t.Fatalf("认证失败应写一条安全事件，实际 %d 条", len(recorder.events))
	}
	event := recorder.events[0]
	if event.Reason != "invalid_token" {
		t.Fatalf("原因码期望 invalid_token，实际 %q", event.Reason)
	}
}

func TestRequireAuthEventFailureDoesNotBlock(t *testing.T) {
	recorder := &stubSecurityRecorder{err: errors.New("审计库不可用")}
	handler := RequireAuthWithEvents(&stubVerifier{}, recorder)(func(http.ResponseWriter, *http.Request) {
		t.Fatal("认证失败时不应调用下游处理函数")
	})

	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/private", nil))

	assertUnauthorized(t, rec)
	if len(recorder.events) != 1 {
		t.Fatalf("即使写入失败也应尝试记录一次，实际 %d 条", len(recorder.events))
	}
}

func TestRequireAuthSuccessRecordsNothing(t *testing.T) {
	recorder := &stubSecurityRecorder{}
	handler := RequireAuthWithEvents(&stubVerifier{claims: &Claims{TenantID: "tenant-1", UserID: "user-1"}}, recorder)(
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})

	rec := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/private", nil)
	request.Header.Set("Authorization", "Bearer token-value")
	handler(rec, request)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("合法令牌应放行，实际状态码 %d", rec.Code)
	}
	if len(recorder.events) != 0 {
		t.Fatalf("认证成功不应写安全事件，实际 %d 条", len(recorder.events))
	}
}

func TestRequireAuthWithSessionRejectsBumpedEpoch(t *testing.T) {
	checker := &stubSessionChecker{err: errors.New("安全纪元不匹配")}
	handler := RequireAuthWithSessionEvents(
		&stubVerifier{claims: &Claims{TenantID: "tenant-1", UserID: "user-1", SecurityEpoch: 1}},
		checker, nil,
	)(func(http.ResponseWriter, *http.Request) {
		t.Fatal("安全纪元递增后旧令牌不应放行")
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/private", nil)
	req.Header.Set("Authorization", "Bearer old-token")
	handler(rec, req)
	assertUnauthorized(t, rec)
	if checker.calls != 1 || checker.sev != 1 {
		t.Fatalf("应以令牌 sev 校验一次会话，calls=%d sev=%d", checker.calls, checker.sev)
	}
}

func TestRequireAuthWithSessionAllowsCurrentEpoch(t *testing.T) {
	checker := &stubSessionChecker{}
	handler := RequireAuthWithSessionEvents(
		&stubVerifier{claims: &Claims{TenantID: "tenant-1", UserID: "user-1", SecurityEpoch: 2}},
		checker, nil,
	)(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/private", nil)
	req.Header.Set("Authorization", "Bearer current-token")
	handler(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("当前安全纪元应放行，实际 %d", rec.Code)
	}
}

func assertUnauthorized(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("应返回 401, got %d", recorder.Code)
	}
	if got := recorder.Header().Get("WWW-Authenticate"); got != "Bearer" {
		t.Fatalf("应设置 WWW-Authenticate: Bearer, got %q", got)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type 不匹配: %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v", err)
	}
	if body["code"] != "unauthorized" {
		t.Fatalf("错误码不匹配: %q", body["code"])
	}
}
