package authz

import (
	"context"
	"errors"
	"testing"
)

type mapResolver map[string][2]string

func (m mapResolver) ResolvePermissionCode(_ context.Context, code string) (string, string, error) {
	pair, ok := m[code]
	if !ok {
		return "", "", errors.New("missing")
	}
	return pair[0], pair[1], nil
}

func TestAuthorizeResolvesSemanticCode(t *testing.T) {
	t.Parallel()
	enforcer, err := New()
	if err != nil {
		t.Fatal(err)
	}
	enforcer.WithCodeResolver(mapResolver{
		"system:config:read": {"/api/v1/system/settings", "GET"},
	})
	tenant := "11111111-1111-1111-1111-111111111111"
	user := "22222222-2222-2222-2222-222222222222"
	if err := enforcer.GrantRole(tenant, user, "admin"); err != nil {
		t.Fatal(err)
	}
	if err := enforcer.GrantPermission(tenant, "admin", "/api/v1/system/settings", "GET"); err != nil {
		t.Fatal(err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenant, user, "system:config:read", "")
	if err != nil || !allowed {
		t.Fatalf("semantic authorize failed: allowed=%v err=%v", allowed, err)
	}
	allowed, err = enforcer.Authorize(context.Background(), tenant, user, "system:missing:code", "")
	if err == nil || allowed {
		t.Fatal("unknown code should error")
	}
	if !errors.Is(err, ErrUnknownPermissionCode) {
		t.Fatalf("want ErrUnknownPermissionCode, got %v", err)
	}
}

func TestLooksLikeSemanticCode(t *testing.T) {
	t.Parallel()
	if !looksLikeSemanticCode("system:config:read") {
		t.Fatal("expected semantic")
	}
	if looksLikeSemanticCode("/api/v1/system/settings") {
		t.Fatal("path must not look like code")
	}
}
