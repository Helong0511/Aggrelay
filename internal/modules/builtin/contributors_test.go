package builtin

import (
	"testing"

	"aggrelay/internal/profile"
)

func TestCollectContributionsIncludesSystemModules(t *testing.T) {
	t.Parallel()
	c, err := CollectContributions(profile.Features{})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Permissions) < 9 {
		t.Fatalf("expected system permission contributions, got %d", len(c.Permissions))
	}
	if len(c.Menus) < 3 {
		t.Fatalf("expected settings/scheduler/openapi menus, got %d", len(c.Menus))
	}
	if len(c.Tasks) != 3 {
		t.Fatalf("expected 3 scheduler tasks, got %d", len(c.Tasks))
	}
	foundUnfreeze := false
	for _, task := range c.Tasks {
		if task.HandlerKey == "system.userlife.unfreeze_expired" {
			foundUnfreeze = true
			break
		}
	}
	if !foundUnfreeze {
		t.Fatal("missing system.userlife.unfreeze_expired task contribution")
	}
	found := false
	for _, p := range c.Permissions {
		if p.Code == "system:config:read" && p.Object == "/api/v1/system/settings" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing system:config:read contribution")
	}
}
