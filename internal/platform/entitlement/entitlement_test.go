package entitlement

import (
	"testing"
	"time"
)

func TestGrantActiveAt(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	before := now.Add(-time.Hour)
	after := now.Add(time.Hour)
	g := Grant{TenantID: "t1", Module: "file.center", Scope: ScopeTenant, Enabled: true, NotBefore: &before, ExpiresAt: &after}
	if !g.ActiveAt(now) {
		t.Fatal("窗口内应有效")
	}
	if g.ActiveAt(after) {
		t.Fatal("到期后应无效")
	}
	g.Enabled = false
	if g.ActiveAt(now) {
		t.Fatal("禁用应无效")
	}
}
