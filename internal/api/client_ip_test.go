package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIPUsesVisitorAddressBehindLoopbackProxy(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("CF-Connecting-IP", "203.0.113.44")
	req.Header.Set("X-Real-IP", "198.51.100.8")
	req.Header.Set("X-Forwarded-For", "203.0.113.44, 198.51.100.8")
	if got := clientIP(req); got != "203.0.113.44" {
		t.Fatalf("应使用登录用户真实 IP，实际 %q", got)
	}
}

func TestClientIPFallsBackToForwardedVisitor(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("X-Forwarded-For", "198.51.100.23, 127.0.0.1")
	req.Header.Set("X-Real-IP", "198.51.100.9")
	if got := clientIP(req); got != "198.51.100.23" {
		t.Fatalf("应使用转发链中的访客地址，实际 %q", got)
	}
}

func TestClientIPIgnoresForwardedHeadersFromDirectClient(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	req.RemoteAddr = "192.0.2.10:443"
	req.Header.Set("CF-Connecting-IP", "203.0.113.44")
	if got := clientIP(req); got != "192.0.2.10" {
		t.Fatalf("直连请求不得信任伪造来源头，实际 %q", got)
	}
}
