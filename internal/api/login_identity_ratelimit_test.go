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
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/user"
	"aggrelay/internal/userx"
)

type stubSecurityEvents struct {
	events []audit.SecurityEvent
}

func (s *stubSecurityEvents) RecordSecurity(_ context.Context, event audit.SecurityEvent) error {
	s.events = append(s.events, event)
	return nil
}

func TestLoginIdentityRateLimitRejectsAfterBurst(t *testing.T) {
	limiter, err := ratelimit.New(0.2, 2, 1000)
	if err != nil {
		t.Fatalf("构造身份限流器失败: %v", err)
	}
	security := &stubSecurityEvents{}
	store := &stubStore{u: activeUser(t, testPassword)}
	handler := newLoginHandler(t, store, &stubIssuer{token: "tok"}).
		WithIdentityLimiter(limiter, security)

	body := `{"tenant_id":"` + testTenantID + `","username":"alice","password":"wrong"}`
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		handler.Login(rec, newLoginRequest(body))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("前 %d 次应返回 401，实际 %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}

	rec := httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(body))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("突发耗尽后应返回 429，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("429 应带 Retry-After=1，实际 %q", got)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("429 响应不是合法 JSON: %v", err)
	}
	if payload["code"] != "too_many_requests" {
		t.Fatalf("期望 too_many_requests，实际 %q", payload["code"])
	}
	if len(security.events) != 1 {
		t.Fatalf("应写入 1 条身份限流安全事件，实际 %d", len(security.events))
	}
	ev := security.events[0]
	if ev.EventType != audit.EventRateLimit || !strings.HasPrefix(ev.Reason, "login_identity_rate_limited:") {
		t.Fatalf("安全事件字段不符: %+v", ev)
	}
	if ev.TenantID != testTenantID || !strings.Contains(ev.Reason, "alice") {
		t.Fatalf("安全事件应含租户与用户名: %+v", ev)
	}
	// 被身份限流拒绝时不得再查库验密。
	if store.hits != 2 {
		t.Fatalf("超限后不应继续查库，期望 hits=2，实际 %d", store.hits)
	}
}

func TestLoginIdentityRateLimitAppliesToMissingUser(t *testing.T) {
	limiter, err := ratelimit.New(0.2, 1, 1000)
	if err != nil {
		t.Fatalf("构造身份限流器失败: %v", err)
	}
	store := &stubStore{err: user.ErrNotFound}
	handler := newLoginHandler(t, store, &stubIssuer{token: "tok"}).
		WithIdentityLimiter(limiter, &stubSecurityEvents{})

	body := `{"tenant_id":"` + testTenantID + `","username":"ghost","password":"whatever"}`
	rec := httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(body))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("首次不存在用户应 401，实际 %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(body))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("不存在用户也应被身份限流，实际 %d", rec.Code)
	}
}

func TestLoginIdentityRateLimitIsolatesUsernames(t *testing.T) {
	limiter, err := ratelimit.New(0.2, 1, 1000)
	if err != nil {
		t.Fatalf("构造身份限流器失败: %v", err)
	}
	store := &stubStore{err: user.ErrNotFound}
	handler := newLoginHandler(t, store, &stubIssuer{token: "tok"}).
		WithIdentityLimiter(limiter, nil)

	alice := `{"tenant_id":"` + testTenantID + `","username":"alice","password":"x"}`
	bob := `{"tenant_id":"` + testTenantID + `","username":"bob","password":"x"}`

	rec := httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(alice))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("alice 首次应 401，实际 %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(alice))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("alice 第二次应 429，实际 %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.Login(rec, newLoginRequest(bob))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bob 应独立桶仍可尝试，实际 %d", rec.Code)
	}
}

func TestLoginIdentityAndIPLimitersCoexist(t *testing.T) {
	identity, err := ratelimit.New(0.2, 5, 1000)
	if err != nil {
		t.Fatalf("构造身份限流器失败: %v", err)
	}
	// IP 回填设极低：哑哈希耗时约数百毫秒，默认 5/s 会在连打间隙回满。
	ipLimiter, err := ratelimit.New(0.001, 2, 1000)
	if err != nil {
		t.Fatalf("构造 IP 限流器失败: %v", err)
	}
	store := &stubStore{err: user.ErrNotFound}
	login := newLoginHandler(t, store, &stubIssuer{token: "tok"}).
		WithIdentityLimiter(identity, nil)
	wrapped := ratelimit.Middleware(ipLimiter, ratelimit.ClientKey)(login.Login)

	// 同 IP、不同用户名：应先撞 IP 桶（burst=2），而非身份桶。
	for i, name := range []string{"user1", "user2"} {
		rec := httptest.NewRecorder()
		body := `{"tenant_id":"` + testTenantID + `","username":"` + name + `","password":"x"}`
		req := newLoginRequest(body)
		req.RemoteAddr = "203.0.113.10:40000"
		wrapped(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次不同用户名应放行到登录层，实际 %d", i+1, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	req := newLoginRequest(`{"tenant_id":"` + testTenantID + `","username":"user3","password":"x"}`)
	req.RemoteAddr = "203.0.113.10:40001"
	wrapped(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("同 IP 突发耗尽后应由 IP 限流返回 429，实际 %d", rec.Code)
	}
}

func TestMFAChallengeIdentityRateLimit(t *testing.T) {
	tickets, err := userx.NewTicketManager(strings.Repeat("z", 40))
	if err != nil {
		t.Fatalf("构造票据管理器失败: %v", err)
	}
	raw, err := tickets.Issue(testTenantID, "22222222-2222-2222-2222-222222222222", "alice")
	if err != nil {
		t.Fatalf("签发挑战票据失败: %v", err)
	}
	limiter, err := ratelimit.New(0.2, 1, 1000)
	if err != nil {
		t.Fatalf("构造身份限流器失败: %v", err)
	}
	security := &stubSecurityEvents{}
	h, err := NewMFAChallengeHandler(&countingMFAVerifier{}, tickets, &stubIssuer{token: "tok"}, time.Hour, nil)
	if err != nil {
		t.Fatalf("构造 MFA 处理器失败: %v", err)
	}
	h.WithIdentityLimiter(limiter, security)

	body := `{"challenge_token":"` + raw + `","code":"123456"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/mfa/challenge", strings.NewReader(body)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("首次 MFA 应进入校验（替身返回失败），实际 %d: %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/mfa/challenge", strings.NewReader(body)))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("MFA 身份限流耗尽后应 429，实际 %d", rec.Code)
	}
	if len(security.events) != 1 || !strings.Contains(security.events[0].Reason, "alice") {
		t.Fatalf("MFA 超限应写安全事件: %+v", security.events)
	}
}

type countingMFAVerifier struct {
	hits int
}

func (c *countingMFAVerifier) VerifyLoginMFA(context.Context, string, string, string, string, string, time.Time) error {
	c.hits++
	return errors.New("invalid")
}
