package builtin

import (
	"testing"

	"aggrelay/internal/platform/module"
	"aggrelay/internal/profile"
)

func TestRouteBindingsCoverExtensionPrefixes(t *testing.T) {
	t.Parallel()
	bindings := RouteBindings()
	if len(bindings) < 8 {
		t.Fatalf("bindings too few: %d", len(bindings))
	}
	g := module.NewGate(EnabledCodes(profile.Features{}), bindings)
	if code, ok := g.ModuleForPath("/api/v1/files/uploads/1"); !ok || code != CodeFileChunked {
		t.Fatalf("uploads -> %s ok=%v", code, ok)
	}
	if code, ok := g.ModuleForPath("/api/v1/files/abc"); !ok || code != CodeFileCenter {
		t.Fatalf("files -> %s ok=%v", code, ok)
	}
	if g.Enabled(CodeFileCenter) {
		t.Fatal("files should be off when features off")
	}
	if !g.Enabled(CodeOpenAPI) {
		t.Fatal("openapi is always enabled in builtin set")
	}
}
