package module

import "testing"

func TestRegisterRejectsDuplicateAndInvalid(t *testing.T) {
	r := NewRegistry()
	if err := r.Register(Static{M: Meta{Code: "a", Name: "A", Version: "1.0.0"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(Static{M: Meta{Code: "a", Name: "A2", Version: "1.0.1"}}); err == nil {
		t.Fatal("重复编码应失败")
	}
	if err := r.Register(Static{M: Meta{Code: "b", Name: "B", Version: "1.0.0", Dependencies: []string{"b"}}}); err == nil {
		t.Fatal("自依赖应失败")
	}
}

func TestValidateEnabledDependenciesAndCycle(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Meta{Code: "core", Name: "Core", Version: "1.0.0"})
	mustRegister(t, r, Meta{Code: "file", Name: "File", Version: "1.0.0", Dependencies: []string{"core"}})
	mustRegister(t, r, Meta{Code: "chunk", Name: "Chunk", Version: "1.0.0", Dependencies: []string{"file"}})
	mustRegister(t, r, Meta{Code: "x", Name: "X", Version: "1.0.0", Dependencies: []string{"y"}})
	mustRegister(t, r, Meta{Code: "y", Name: "Y", Version: "1.0.0", Dependencies: []string{"x"}})

	if err := r.ValidateEnabled([]string{"chunk", "file", "core"}); err != nil {
		t.Fatalf("合法依赖应通过: %v", err)
	}
	if err := r.ValidateEnabled([]string{"chunk"}); err == nil {
		t.Fatal("缺少依赖应失败")
	}
	if err := r.ValidateEnabled([]string{"x", "y"}); err == nil {
		t.Fatal("环依赖应失败")
	}
	if err := r.ValidateEnabled([]string{"missing"}); err == nil {
		t.Fatal("未注册模块应失败")
	}
}

func TestListSorted(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Meta{Code: "z", Name: "Z", Version: "1.0.0"})
	mustRegister(t, r, Meta{Code: "a", Name: "A", Version: "1.0.0"})
	list := r.List()
	if len(list) != 2 || list[0].Code != "a" || list[1].Code != "z" {
		t.Fatalf("应按编码排序: %+v", list)
	}
}

type contribMod struct {
	Static
	perms []PermissionSpec
	menus []MenuSpec
	tasks []TaskSpec
}

func (c contribMod) RegisterPermissions() []PermissionSpec { return c.perms }
func (c contribMod) RegisterMenus() []MenuSpec             { return c.menus }
func (c contribMod) RegisterTasks() []TaskSpec             { return c.tasks }

func TestCollectContributions(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, Meta{Code: "core", Name: "Core", Version: "1.0.0"})
	if err := r.Register(contribMod{
		Static: Static{M: Meta{Code: "sys", Name: "Sys", Version: "1.0.0", Dependencies: []string{"core"}}},
		perms:  []PermissionSpec{{Object: "/api/v1/x", Action: "GET", Code: "sys:x:read"}},
		menus:  []MenuSpec{{Path: "/x", LabelKey: "x"}},
		tasks:  []TaskSpec{{JobKey: "sys.job", HandlerKey: "sys.job", CronExpr: "0 * * * *", Name: "j"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := r.CollectPermissions([]string{"sys", "core"}); len(got) != 1 || got[0].Code != "sys:x:read" {
		t.Fatalf("permissions: %+v", got)
	}
	if got := r.CollectMenus([]string{"sys"}); len(got) != 1 || got[0].Path != "/x" {
		t.Fatalf("menus: %+v", got)
	}
	if got := r.CollectTasks(nil); len(got) != 1 || got[0].JobKey != "sys.job" {
		t.Fatalf("tasks: %+v", got)
	}
	if got := r.CollectPermissions([]string{"core"}); len(got) != 0 {
		t.Fatalf("core 无贡献时应为空: %+v", got)
	}
}

func mustRegister(t *testing.T, r *Registry, m Meta) {
	t.Helper()
	if err := r.Register(Static{M: m}); err != nil {
		t.Fatal(err)
	}
}
