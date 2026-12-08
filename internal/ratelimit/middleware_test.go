package ratelimit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"aggrelay/internal/audit"
)

func TestIdentityKeyJoinsTenantAndUsername(t *testing.T) {
	got := IdentityKey("tenant-a", "alice")
	if got != "tenant-a:alice" {
		t.Fatalf("IdentityKey 应为 tenant:username，实际 %q", got)
	}
	if IdentityKey(" t ", " a ") != "t:a" {
		t.Fatal("IdentityKey 应裁剪空白")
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

type failingAllowance struct{}

func (failingAllowance) AllowContext(context.Context, string) (bool, error) {
	return false, errors.New("限流后端不可用")
}

func TestMiddlewareReturns503WhenLimiterFails(t *testing.T) {
	calls := 0
	recorder := &stubSecurityRecorder{}
	handler := MiddlewareWithEvents(failingAllowance{}, ClientKey, recorder)(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusNoContent)
	})

	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil))

	if calls != 0 {
		t.Fatal("限流判定失败时不应进入处理器")
	}
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("应返回 503，实际 %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("503 响应应为合法 JSON: %v", err)
	}
	if body["code"] != "rate_limiter_unavailable" {
		t.Fatalf("错误码期望 rate_limiter_unavailable，实际 %q", body["code"])
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control 期望 no-store，实际 %q", got)
	}
	if len(recorder.events) != 0 {
		t.Fatalf("限流判定失败不应写安全事件，实际 %d 条", len(recorder.events))
	}
}

func TestMiddlewareReturns429WhenLimited(t *testing.T) {
	l, err := New(0.1, 1, 10)
	if err != nil {
		t.Fatalf("构造限流器失败: %v", err)
	}

	calls := 0
	handler := Middleware(l, ClientKey)(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusNoContent)
	})

	first := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	first.RemoteAddr = "127.0.0.1:50001"
	rec := httptest.NewRecorder()
	handler(rec, first)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("首次请求应放行，实际状态码 %d", rec.Code)
	}

	second := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	second.RemoteAddr = "127.0.0.1:50002"
	rec = httptest.NewRecorder()
	handler(rec, second)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("超限请求应返回 429，实际 %d", rec.Code)
	}
	if calls != 1 {
		t.Fatalf("超限请求不得进入处理器，实际调用 %d 次", calls)
	}
	if got := rec.Header().Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After 期望 1，实际 %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control 期望 no-store，实际 %q", got)
	}

	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 响应应为合法 JSON: %v", err)
	}
	if body["code"] != "too_many_requests" {
		t.Fatalf("错误码期望 too_many_requests，实际 %q", body["code"])
	}
	if body["message"] == "" {
		t.Fatal("错误消息不能为空")
	}
}

func TestMiddlewareRecordsRateLimitEvent(t *testing.T) {
	l, err := New(0.1, 1, 10)
	if err != nil {
		t.Fatalf("构造限流器失败: %v", err)
	}

	recorder := &stubSecurityRecorder{}
	handler := MiddlewareWithEvents(l, ClientKey, recorder)(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	first := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	first.RemoteAddr = "127.0.0.1:50001"
	handler(httptest.NewRecorder(), first)

	second := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	second.RemoteAddr = "127.0.0.1:50002"
	second.Header.Set("User-Agent", "agent")
	rec := httptest.NewRecorder()
	handler(rec, second)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("超限请求应返回 429，实际 %d", rec.Code)
	}
	if len(recorder.events) != 1 {
		t.Fatalf("限流拒绝应写一条安全事件，实际 %d 条", len(recorder.events))
	}
	event := recorder.events[0]
	if event.EventType != audit.EventRateLimit {
		t.Fatalf("事件类型期望 %q，实际 %q", audit.EventRateLimit, event.EventType)
	}
	if event.Reason != "rate_limit_exceeded" {
		t.Fatalf("原因码期望 rate_limit_exceeded，实际 %q", event.Reason)
	}
	if event.Method != http.MethodPost || event.Route != "/api/v1/auth/login" {
		t.Fatalf("请求信息不匹配: %+v", event)
	}
	if event.ClientIP != "127.0.0.1" {
		t.Fatalf("客户端地址期望 127.0.0.1，实际 %q", event.ClientIP)
	}
	if event.UserAgent != "agent" {
		t.Fatalf("User-Agent 不匹配: %q", event.UserAgent)
	}
}

func TestMiddlewareEventFailureDoesNotBlock429(t *testing.T) {
	l, err := New(0.1, 1, 10)
	if err != nil {
		t.Fatalf("构造限流器失败: %v", err)
	}

	recorder := &stubSecurityRecorder{err: errors.New("审计库不可用")}
	handler := MiddlewareWithEvents(l, ClientKey, recorder)(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	first := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	first.RemoteAddr = "127.0.0.1:50001"
	handler(httptest.NewRecorder(), first)

	second := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	second.RemoteAddr = "127.0.0.1:50002"
	rec := httptest.NewRecorder()
	handler(rec, second)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("安全事件写入失败不应改变 429 响应，实际 %d", rec.Code)
	}
	if len(recorder.events) != 1 {
		t.Fatalf("即使写入失败也应尝试记录一次，实际 %d 条", len(recorder.events))
	}
}

func TestClientKeyTrustsRealIPOnlyFromLoopback(t *testing.T) {
	cases := []struct {
		name       string
		remoteAddr string
		realIP     string
		want       string
	}{
		{name: "回环直连信任转发地址", remoteAddr: "127.0.0.1:5000", realIP: "203.0.113.7", want: "203.0.113.7"},
		{name: "回环直连非法转发地址回退", remoteAddr: "127.0.0.1:5000", realIP: "not-an-ip", want: "127.0.0.1"},
		{name: "非回环直连忽略转发地址", remoteAddr: "198.51.100.20:5000", realIP: "203.0.113.7", want: "198.51.100.20"},
		{name: "无转发头使用直连地址", remoteAddr: "192.0.2.9:5000", want: "192.0.2.9"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tc.remoteAddr
			if tc.realIP != "" {
				r.Header.Set("X-Real-IP", tc.realIP)
			}
			if got := ClientKey(r); got != tc.want {
				t.Fatalf("期望 %q，实际 %q", tc.want, got)
			}
		})
	}
}
