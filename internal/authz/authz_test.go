package authz

import (
	"context"
	"errors"
	"sync"
	"testing"
)

const (
	tenantA = "tenant-a"
	tenantB = "tenant-b"
	userOne = "user-1"
	roleAdm = "role-admin"
	objUser = "/api/v1/users"
)

func newEnforcer(t *testing.T) *Enforcer {
	t.Helper()
	enforcer, err := New()
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}
	return enforcer
}

func TestAuthorizeDeniesByDefault(t *testing.T) {
	enforcer := newEnforcer(t)
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("默认拒绝不应返回错误: %v", err)
	}
	if allowed {
		t.Fatal("未配置任何策略时必须默认拒绝")
	}
}

func TestGrantRoleAndPermission(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}

	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("未绑定角色的用户不应获得权限")
	}

	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	allowed, err = enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if !allowed {
		t.Fatal("绑定角色后应获得租户内权限")
	}
}

func TestCrossTenantIsolation(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	// 同名角色在另一租户绑定，不能继承 tenant-a 的策略。
	if err := enforcer.GrantRole(tenantB, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}

	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil || !allowed {
		t.Fatalf("本租户应被允许, allowed=%v err=%v", allowed, err)
	}
	allowed, err = enforcer.Authorize(context.Background(), tenantB, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("跨租户不得复用角色授权")
	}
}

func TestPathParameterMatch(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, "/api/v1/users/:id", "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, "/api/v1/users/42", "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if !allowed {
		t.Fatal("keyMatch2 应匹配路径参数")
	}
}

func TestActionIsolation(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("GET 权限不得用于 POST")
	}
}

func TestRevokeRoleAndPermission(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	if err := enforcer.RevokeRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("解除角色失败: %v", err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("解除角色后不应再获得权限")
	}

	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	if err := enforcer.RevokePermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("撤销权限失败: %v", err)
	}
	allowed, err = enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("撤销权限后不应再放行")
	}
}

func TestValidation(t *testing.T) {
	enforcer := newEnforcer(t)
	cases := []struct {
		name string
		call func() error
		want error
	}{
		{"空租户授权判定", func() error {
			_, err := enforcer.Authorize(context.Background(), "", userOne, objUser, "GET")
			return err
		}, ErrEmptyTenant},
		{"空用户授权判定", func() error {
			_, err := enforcer.Authorize(context.Background(), tenantA, " ", objUser, "GET")
			return err
		}, ErrEmptyUser},
		{"空对象授权判定", func() error {
			_, err := enforcer.Authorize(context.Background(), tenantA, userOne, "", "GET")
			return err
		}, ErrEmptyPermission},
		{"空动作授权判定", func() error {
			_, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "")
			return err
		}, ErrEmptyPermission},
		{"空角色绑定", func() error {
			return enforcer.GrantRole(tenantA, userOne, "")
		}, ErrEmptyRole},
		{"空租户授予权限", func() error {
			return enforcer.GrantPermission("", roleAdm, objUser, "GET")
		}, ErrEmptyTenant},
		{"空对象授予权限", func() error {
			return enforcer.GrantPermission(tenantA, roleAdm, "", "GET")
		}, ErrEmptyPermission},
	}
	for _, tc := range cases {
		if err := tc.call(); !errors.Is(err, tc.want) {
			t.Fatalf("%s: 期望 %v, got %v", tc.name, tc.want, err)
		}
	}
}

func TestConcurrentAccess(t *testing.T) {
	enforcer := newEnforcer(t)
	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "GET"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}

	const workers = 32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(index int) {
			defer wg.Done()
			user := userOne
			if index%2 == 0 {
				if err := enforcer.GrantRole(tenantA, user, roleAdm); err != nil {
					t.Errorf("并发绑定角色失败: %v", err)
					return
				}
			}
			if _, err := enforcer.Authorize(context.Background(), tenantA, user, objUser, "GET"); err != nil {
				t.Errorf("并发授权判定失败: %v", err)
			}
		}(i)
	}
	wg.Wait()
}
