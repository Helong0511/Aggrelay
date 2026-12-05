package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

	"aggrelay/internal/auth"
	"aggrelay/internal/user"
)

const testTenantID = "11111111-1111-1111-1111-111111111111"

type stubStore struct {
	existing  *user.User
	findErr   error
	findHits  int
	created   *user.User
	createErr error
}

func (s *stubStore) FindByUsername(context.Context, string, string) (*user.User, error) {
	s.findHits++
	return s.existing, s.findErr
}

func (s *stubStore) Create(_ context.Context, u *user.User) error {
	s.created = u
	return s.createErr
}

type stubEnforcer struct {
	roles   []string
	perms   []string
	roleErr error
	permErr error
}

func (s *stubEnforcer) GrantRole(tenantID, userID, role string) error {
	s.roles = append(s.roles, tenantID+":"+userID+":"+role)
	return s.roleErr
}

func (s *stubEnforcer) GrantPermission(tenantID, role, obj, act string) error {
	s.perms = append(s.perms, tenantID+":"+role+":"+obj+":"+act)
	return s.permErr
}

func validOptions() Options {
	return Options{
		TenantID: testTenantID,
		Username: " Admin ",
		Password: "strong-password",
		Role:     "Admin",
	}
}

func TestRunCreatesFirstAdmin(t *testing.T) {
	store := &stubStore{findErr: user.ErrNotFound}
	enforcer := &stubEnforcer{}

	result, err := Run(context.Background(), store, enforcer, validOptions())
	if err != nil {
		t.Fatalf("引导失败: %v", err)
	}
	if !result.Created || store.created == nil {
		t.Fatal("用户不存在时应创建首个管理员")
	}
	if store.created.TenantID != testTenantID || store.created.Username != "admin" ||
		store.created.Status != user.StatusActive {
		t.Fatalf("创建用户字段不匹配: %+v", store.created)
	}
	matched, err := auth.VerifyPassword(store.created.PasswordHash, "strong-password")
	if err != nil || !matched {
		t.Fatalf("密码哈希无法校验: matched=%v err=%v", matched, err)
	}
	if result.UserID != store.created.ID || result.Username != "admin" || result.Role != "admin" {
		t.Fatalf("引导结果不匹配: %+v", result)
	}
	if len(enforcer.roles) != 1 || enforcer.roles[0] != testTenantID+":"+store.created.ID+":admin" {
		t.Fatalf("角色绑定不匹配: %v", enforcer.roles)
	}
	if len(enforcer.perms) != len(DefaultAdminPermissions()) || result.Granted != len(enforcer.perms) {
		t.Fatalf("权限数量不匹配: %d / %+v", len(enforcer.perms), result)
	}
	for i, want := range DefaultAdminPermissions() {
		expect := testTenantID + ":admin:" + want.Object + ":" + want.Action
		if enforcer.perms[i] != expect {
			t.Fatalf("权限授予不匹配: got %q want %q", enforcer.perms[i], expect)
		}
	}
}

func TestRunReusesActiveUser(t *testing.T) {
	existing := &user.User{
		ID:       "33333333-3333-3333-3333-333333333333",
		TenantID: testTenantID,
		Username: "admin",
		Status:   user.StatusActive,
	}
	store := &stubStore{existing: existing}
	opts := validOptions()
	opts.Password = ""

	result, err := Run(context.Background(), store, &stubEnforcer{}, opts)
	if err != nil {
		t.Fatalf("引导失败: %v", err)
	}
	if result.Created || store.created != nil {
		t.Fatal("已存在的 active 用户不应重复创建")
	}
	if result.UserID != existing.ID {
		t.Fatalf("应复用已有用户，实际 %+v", result)
	}
}

func TestRunRejectsUnavailableUser(t *testing.T) {
	store := &stubStore{existing: &user.User{
		ID:       "33333333-3333-3333-3333-333333333333",
		TenantID: testTenantID,
		Username: "admin",
		Status:   "disabled",
	}}
	enforcer := &stubEnforcer{}

	if _, err := Run(context.Background(), store, enforcer, validOptions()); err == nil {
		t.Fatal("非 active 用户不得被授予管理员角色")
	}
	if len(enforcer.roles) != 0 || len(enforcer.perms) != 0 {
		t.Fatalf("拒绝后不得写入任何授权: %v %v", enforcer.roles, enforcer.perms)
	}
}

func TestRunValidatesOptions(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Options)
	}{
		{name: "租户非 UUID", mutate: func(o *Options) { o.TenantID = "tenant" }},
		{name: "用户名为空", mutate: func(o *Options) { o.Username = " " }},
		{name: "用户名含中文", mutate: func(o *Options) { o.Username = "管理员" }},
		{name: "角色非法", mutate: func(o *Options) { o.Role = "a b" }},
		{name: "权限对象非法", mutate: func(o *Options) {
			o.Permissions = []Permission{{Object: "api/v1/users", Action: "POST"}}
		}},
		{name: "权限动作非法", mutate: func(o *Options) {
			o.Permissions = []Permission{{Object: "/api/v1/users", Action: " "}}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &stubStore{}
			opts := validOptions()
			tc.mutate(&opts)

			if _, err := Run(context.Background(), store, &stubEnforcer{}, opts); err == nil {
				t.Fatal("非法输入应返回错误")
			}
			if store.findHits != 0 {
				t.Fatal("非法输入不得访问用户存储")
			}
		})
	}
}

func TestRunRequiresPasswordWhenCreating(t *testing.T) {
	store := &stubStore{findErr: user.ErrNotFound}
	opts := validOptions()
	opts.Password = "short"

	if _, err := Run(context.Background(), store, &stubEnforcer{}, opts); err == nil {
		t.Fatal("新建用户时弱密码应被拒绝")
	}
	if store.created != nil {
		t.Fatal("弱密码不得写入用户")
	}
}

func TestRunPropagatesStoreErrors(t *testing.T) {
	if _, err := Run(context.Background(),
		&stubStore{findErr: errors.New("db down")}, &stubEnforcer{}, validOptions()); err == nil {
		t.Fatal("查询失败应返回错误")
	}

	if _, err := Run(context.Background(),
		&stubStore{findErr: user.ErrNotFound, createErr: user.ErrConflict},
		&stubEnforcer{}, validOptions()); err == nil ||
		!strings.Contains(err.Error(), "创建首个管理员用户失败") {
		t.Fatalf("创建失败应返回错误，实际 %v", err)
	}
}

func TestRunPropagatesEnforcerErrors(t *testing.T) {
	existing := &user.User{
		ID:       "33333333-3333-3333-3333-333333333333",
		TenantID: testTenantID,
		Username: "admin",
		Status:   user.StatusActive,
	}
	store := &stubStore{existing: existing}

	if _, err := Run(context.Background(), store,
		&stubEnforcer{roleErr: errors.New("persist down")}, validOptions()); err == nil {
		t.Fatal("角色绑定失败应返回错误")
	}
	if _, err := Run(context.Background(), store,
		&stubEnforcer{permErr: errors.New("persist down")}, validOptions()); err == nil {
		t.Fatal("权限授予失败应返回错误")
	}
}
