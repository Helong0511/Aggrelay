package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRedactSensitiveHeadersKeepsInnerAccessAndMasksAfterwards(t *testing.T) {
	var seen string
	handler := RedactSensitiveHeaders(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusInternalServerError)
	})
	r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	r.Header.Set("Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.fake.signature")
	r.Header.Set("Cookie", "session=secret-value")
	r.Header.Set("X-Api-Key", "ak_fake_key")
	r.Header.Set("Idempotency-Key", "keep-me")
	w := httptest.NewRecorder()
	handler(w, r)

	if seen != "Bearer eyJhbGciOiJIUzI1NiJ9.fake.signature" {
		t.Fatalf("内层中间件必须能读到原始凭据, got %q", seen)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("响应码应透传, got %d", w.Code)
	}
	for _, name := range []string{"Authorization", "Cookie", "X-Api-Key"} {
		if got := r.Header.Get(name); got != redactedHeaderValue {
			t.Fatalf("请求头 %s 未脱敏: %q", name, got)
		}
	}
	if got := r.Header.Get("Idempotency-Key"); got != "keep-me" {
		t.Fatalf("非敏感头不应被改写: %q", got)
	}
}

func TestRedactSensitiveHeadersMasksOnPanic(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	r.Header.Set("Authorization", "Bearer fake")
	handler := RedactSensitiveHeaders(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})
	func() {
		defer func() { _ = recover() }()
		handler(httptest.NewRecorder(), r)
	}()
	if got := r.Header.Get("Authorization"); got != redactedHeaderValue {
		t.Fatalf("panic 路径也必须脱敏: %q", got)
	}
}

func TestRedactHeadersNilSafe(t *testing.T) {
	redactHeaders(nil)
	redactHeaders(&http.Request{})
}
