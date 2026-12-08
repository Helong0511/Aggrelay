package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeChecker struct {
	name     string
	required bool
	err      error
}

func (f fakeChecker) Name() string { return f.name }

func (f fakeChecker) Required() bool { return f.required }

func (f fakeChecker) Check(context.Context) error { return f.err }

func TestHealthzAlwaysOK(t *testing.T) {
	recorder := httptest.NewRecorder()
	Healthz(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", recorder.Code)
	}
}

func TestReadyzRequiredFailureReturns503(t *testing.T) {
	handler := Readyz(
		fakeChecker{name: "postgres", required: true, err: errors.New("connection refused")},
		fakeChecker{name: "redis", required: false},
	)
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("必需依赖失败应返回 503，实际 %d", recorder.Code)
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body.Status != "unavailable" {
		t.Fatalf("status 期望 unavailable，实际 %s", body.Status)
	}
}

func TestReadyzOptionalFailureDegrades(t *testing.T) {
	handler := Readyz(
		fakeChecker{name: "postgres", required: true},
		fakeChecker{name: "redis", required: false, err: errors.New("timeout")},
	)
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("可选依赖失败不应返回 503，实际 %d", recorder.Code)
	}
	var body struct {
		Status string `json:"status"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Error  string `json:"error"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body.Status != "ok" {
		t.Fatalf("status 期望 ok，实际 %s", body.Status)
	}
	for _, check := range body.Checks {
		if check.Error != "" {
			t.Fatalf("就绪响应不得包含错误原文，检查项 %s 含 %q", check.Name, check.Error)
		}
		if check.Name == "redis" && check.Status != "degraded" {
			t.Fatalf("redis 期望 degraded，实际 %s", check.Status)
		}
	}
}

func TestRequestIDPreservesValidValue(t *testing.T) {
	var got string
	handler := RequestID(func(w http.ResponseWriter, r *http.Request) {
		got = RequestIDFromContext(r.Context())
	})
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(requestIDHeader, "trace-ABC_123")
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	if got != "trace-ABC_123" {
		t.Fatalf("上下文中的请求 ID 不匹配: %s", got)
	}
	if recorder.Header().Get(requestIDHeader) != "trace-ABC_123" {
		t.Fatal("响应头未回写请求 ID")
	}
}

func TestRequestIDReplacesIllegalValue(t *testing.T) {
	var got string
	handler := RequestID(func(w http.ResponseWriter, r *http.Request) {
		got = RequestIDFromContext(r.Context())
	})
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(requestIDHeader, "bad id\ninjected")
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	if got == "bad id\ninjected" || len(got) != 32 {
		t.Fatalf("非法请求 ID 应被替换为 32 位十六进制，实际 %q", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	handler := SecurityHeaders(func(http.ResponseWriter, *http.Request) {})
	recorder := httptest.NewRecorder()
	handler(recorder, httptest.NewRequest(http.MethodGet, "/", nil))

	headers := recorder.Header()
	if headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("缺少 X-Content-Type-Options")
	}
	if headers.Get("X-Frame-Options") != "DENY" {
		t.Fatal("缺少 X-Frame-Options")
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Fatal("缺少 Cache-Control")
	}
	if headers.Get("Permissions-Policy") != permissionsPolicy {
		t.Fatalf("Permissions-Policy 与常量不一致: %q", headers.Get("Permissions-Policy"))
	}
	if !strings.Contains(headers.Get("Permissions-Policy"), "unload=()") {
		t.Fatal("Permissions-Policy 未显式禁用 unload")
	}
}

func TestPrivateNetworkOnly(t *testing.T) {
	called := 0
	handler := PrivateNetworkOnly(func(w http.ResponseWriter, _ *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	})
	cases := []struct {
		addr string
		want int
	}{
		{"127.0.0.1:1234", http.StatusOK},
		{"[::1]:1234", http.StatusOK},
		{"10.1.2.3:1234", http.StatusOK},
		{"172.16.0.1:1234", http.StatusOK},
		{"172.31.255.254:1234", http.StatusOK},
		{"192.168.10.2:1234", http.StatusOK},
		{"169.254.1.2:1234", http.StatusOK},
		{"8.8.8.8:1234", http.StatusNotFound},
		{"172.32.0.1:1234", http.StatusNotFound},
		{"203.0.113.8:1234", http.StatusNotFound},
		{"not-an-address", http.StatusNotFound},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		req.RemoteAddr = tc.addr
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("RemoteAddr=%s 期望 %d，实际 %d", tc.addr, tc.want, rec.Code)
		}
	}
	if called != 7 {
		t.Fatalf("仅私网地址应进入指标处理器，实际调用 %d 次", called)
	}
}
