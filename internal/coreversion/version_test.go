package coreversion

import "testing"

func TestInfo(t *testing.T) {
	t.Parallel()
	info := Info()
	if info["product"] != Product || info["core_version"] != Core || info["codename"] != Codename {
		t.Fatalf("unexpected info: %#v", info)
	}
	if Core == "" || Product == "" {
		t.Fatal("version constants must not be empty")
	}
}
