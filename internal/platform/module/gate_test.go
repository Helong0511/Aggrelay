package module

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aggrelay/internal/platform/access"
)

func TestGateLongestPrefixAndRequire(t *testing.T) {
	t.Parallel()
	g := NewGate([]string{"file.center"}, []RouteBinding{
		{ModuleCode: "file.center", PathPrefix: "/api/v1/files"},
		{ModuleCode: "file.chunked", PathPrefix: "/api/v1/uploads"},
		{ModuleCode: "file.center", PathPrefix: "/api/v1/files/meta"},
	})
	code, ok := g.ModuleForPath("/api/v1/files/meta/x")
	if !ok || code != "file.center" {
		// 更长前缀应优先；meta 绑定更长
		t.Fatalf("got %s ok=%v", code, ok)
	}
	if g.Enabled("file.chunked") {
		t.Fatal("chunked should be disabled")
	}

	h := g.Require("file.chunked")(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), access.CodeModuleDisabled) {
		t.Fatalf("body=%s", rec.Body.String())
	}

	okH := g.Require("file.center")(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	rec2 := httptest.NewRecorder()
	okH(rec2, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec2.Code != http.StatusNoContent {
		t.Fatalf("status=%d", rec2.Code)
	}
}

func TestGateRequirePathCorePassthrough(t *testing.T) {
	t.Parallel()
	g := NewGate(nil, []RouteBinding{
		{ModuleCode: "task.center", PathPrefix: "/api/v1/tasks"},
	})
	called := false
	h := g.RequirePath()(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/users", nil))
	if !called || rec.Code != http.StatusOK {
		t.Fatal("core path should pass")
	}
	rec2 := httptest.NewRecorder()
	h(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil))
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("disabled module status=%d", rec2.Code)
	}
}
