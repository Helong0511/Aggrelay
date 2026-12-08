package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/rbac"
)

// fakeAdminStore 是可观测的设置存储替身，用于验证 handler 的校验与拒绝路径，
// 不连接真实数据库；事务一致性由 internal/rbac/store_test.go 用 sqlmock 覆盖。
type fakeAdminStore struct {
	rolesDefined bool
	catalog      []rbac.PermissionPoint
	setRolesErr  error
	setPermsErr  error
	lastRoles    []string
	lastPolicies []rbac.PolicyInput
	lastRole     string
	userStatus   string
}

func (f *fakeAdminStore) ListRoles(context.Context, string) ([]rbac.Role, error) {
	return []rbac.Role{}, nil
}
func (f *fakeAdminStore) RoleDefined(context.Context, string, string) (bool, error) {
	return f.rolesDefined, nil
}
func (f *fakeAdminStore) CreateRole(context.Context, string, rbac.RoleInput, rbac.Change) (*rbac.Role, error) {
	return &rbac.Role{}, nil
}
func (f *fakeAdminStore) UpdateRole(context.Context, string, string, rbac.RoleInput, rbac.Change) (*rbac.Role, error) {
	return &rbac.Role{}, nil
}
func (f *fakeAdminStore) DeleteRole(context.Context, string, string, rbac.Change) error { return nil }
func (f *fakeAdminStore) ListPermissionCatalog(context.Context) ([]rbac.PermissionPoint, error) {
	return f.catalog, nil
}
func (f *fakeAdminStore) UpdatePermissionPoint(context.Context, int64, rbac.PermissionInput, rbac.Change) (*rbac.PermissionPoint, error) {
	return &rbac.PermissionPoint{}, nil
}
func (f *fakeAdminStore) GetUser(context.Context, string, string) (*rbac.UserSettings, error) {
	status := f.userStatus
	if status == "" {
		status = "active"
	}
	return &rbac.UserSettings{Status: status}, nil
}
func (f *fakeAdminStore) UpdateUser(context.Context, string, string, rbac.UserInput, rbac.Change) (*rbac.UserSettings, error) {
	return &rbac.UserSettings{}, nil
}
func (f *fakeAdminStore) UpdateUserWithRoles(context.Context, string, string, rbac.UserInput, []string, rbac.Change) (*rbac.UserSettings, error) {
	return &rbac.UserSettings{}, nil
}
func (f *fakeAdminStore) SetPassword(context.Context, string, string, string, rbac.Change) error {
	return nil
}
func (f *fakeAdminStore) SetUserRoles(_ context.Context, _, _ string, roles []string, _ rbac.Change) error {
	f.lastRoles = roles
	return f.setRolesErr
}
func (f *fakeAdminStore) SetRolePermissions(_ context.Context, _, role string,
	policies []rbac.PolicyInput, _ rbac.Change) error {
	f.lastRole, f.lastPolicies = role, policies
	return f.setPermsErr
}
func (f *fakeAdminStore) ListAudit(context.Context, string, rbac.AuditQuery) ([]rbac.AuditEntry, bool, error) {
	return []rbac.AuditEntry{}, false, nil
}

func newAdminHandler(t *testing.T, store *fakeAdminStore) *AdminHandler {
	t.Helper()
	h, err := NewAdminHandler(store, nil)
	if err != nil {
		t.Fatalf("构造设置处理器失败: %v", err)
	}
	return h
}

func adminRequest(method, path, body string, vars map[string]string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer test-token")
	return pathvar.WithVars(r, vars)
}

func TestAdminRequiresAuthentication(t *testing.T) {
	h := newAdminHandler(t, &fakeAdminStore{})
	w := httptest.NewRecorder()
	h.ListRoles(w, httptest.NewRequest(http.MethodGet, "/api/v1/roles", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未认证应返回 401, got=%d", w.Code)
	}
}

func TestWriteAdminErrorMapsLastAdminConflict(t *testing.T) {
	w := httptest.NewRecorder()
	writeAdminError(w, rbac.ErrLastAdmin)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "last_admin_required") {
		t.Fatalf("最后管理员错误应映射为 409，实际 %d: %s", w.Code, w.Body.String())
	}
}

func TestAdminValidationMatrix(t *testing.T) {
	cases := []struct {
		name     string
		store    *fakeAdminStore
		handler  func(*AdminHandler) http.HandlerFunc
		method   string
		path     string
		body     string
		vars     map[string]string
		wantCode int
	}{
		{
			name: "非法用户 UUID", store: &fakeAdminStore{},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.GetUser },
			method:  http.MethodGet, path: "/api/v1/users/nope", body: ``,
			vars: map[string]string{"id": "not-a-uuid"}, wantCode: http.StatusBadRequest,
		},
		{
			name: "状态必须走生命周期接口", store: &fakeAdminStore{},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.UpdateUser },
			method:  http.MethodPut, path: "/api/v1/users/" + testAdminID,
			body: `{"display_name":"x","email":"","phone":"","locale":"zh-CN","timezone":"UTC","notes":"","status":"disabled"}`,
			vars: map[string]string{"id": testAdminID}, wantCode: http.StatusBadRequest,
		},
		{
			name: "拒绝未登记的幽灵角色", store: &fakeAdminStore{rolesDefined: false},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.SetUserRoles },
			method:  http.MethodPut, path: "/api/v1/users/" + testTargetUserID + "/roles",
			body: `{"roles":["ghost-role"]}`,
			vars: map[string]string{"id": testTargetUserID}, wantCode: http.StatusBadRequest,
		},
		{
			name: "拒绝未登记的幽灵权限策略", store: &fakeAdminStore{catalog: []rbac.PermissionPoint{}},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.SetRolePermissions },
			method:  http.MethodPut, path: "/api/v1/roles/admin/permissions",
			body: `{"policies":[{"object":"/api/v1/ghost","action":"GET"}]}`,
			vars: map[string]string{"name": "admin"}, wantCode: http.StatusBadRequest,
		},
		{
			name: "重置密码长度不足", store: &fakeAdminStore{},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.ResetPassword },
			method:  http.MethodPost, path: "/api/v1/users/" + testTargetUserID + "/password",
			body: `{"password":"short"}`,
			vars: map[string]string{"id": testTargetUserID}, wantCode: http.StatusBadRequest,
		},
		{
			name: "功能点标识非法", store: &fakeAdminStore{},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.UpdatePermissionPoint },
			method:  http.MethodPut, path: "/api/v1/permission-catalog/abc", body: `{}`,
			vars: map[string]string{"id": "abc"}, wantCode: http.StatusBadRequest,
		},
		{
			name: "审计 limit 越界", store: &fakeAdminStore{},
			handler: func(h *AdminHandler) http.HandlerFunc { return h.ListAudit },
			method:  http.MethodGet, path: "/api/v1/audit-logs?limit=9999", body: ``,
			vars: map[string]string{}, wantCode: http.StatusBadRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newAdminHandler(t, tc.store)
			w := httptest.NewRecorder()
			withAuth(tc.handler(h))(w, adminRequest(tc.method, tc.path, tc.body, tc.vars))
			if w.Code != tc.wantCode {
				t.Fatalf("期望 %d, got=%d body=%s", tc.wantCode, w.Code, w.Body.String())
			}
		})
	}
}

func TestAdminUpdateUserRejectsLifecycleStatusChangeCode(t *testing.T) {
	h := newAdminHandler(t, &fakeAdminStore{userStatus: "active"})
	w := httptest.NewRecorder()
	withAuth(h.UpdateUser)(w, adminRequest(http.MethodPut,
		"/api/v1/users/"+testTargetUserID,
		`{"display_name":"x","email":"","phone":"","locale":"zh-CN","timezone":"UTC","notes":"","status":"frozen"}`,
		map[string]string{"id": testTargetUserID}))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "status_via_lifecycle_only") {
		t.Fatalf("跨生命周期改状态应返回专用错误码，实际 %d: %s", w.Code, w.Body.String())
	}
}

func TestAdminBatchAuthorizationHappyPath(t *testing.T) {
	store := &fakeAdminStore{
		rolesDefined: true,
		catalog: []rbac.PermissionPoint{
			{Object: "/api/v1/files", Action: "GET"},
			{Object: "/api/v1/files", Action: "POST"},
		},
	}
	h := newAdminHandler(t, store)

	w := httptest.NewRecorder()
	withAuth(h.SetUserRoles)(w, adminRequest(http.MethodPut,
		"/api/v1/users/"+testTargetUserID+"/roles",
		`{"roles":["admin","member","admin"]}`, map[string]string{"id": testTargetUserID}))
	if w.Code != http.StatusOK {
		t.Fatalf("批量角色设置应成功, got=%d body=%s", w.Code, w.Body.String())
	}
	if len(store.lastRoles) != 2 {
		t.Fatalf("重复角色未去重: %+v", store.lastRoles)
	}

	w = httptest.NewRecorder()
	withAuth(h.SetRolePermissions)(w, adminRequest(http.MethodPut, "/api/v1/roles/admin/permissions",
		`{"policies":[{"object":"/api/v1/files","action":"GET"},{"object":"/api/v1/files","action":"GET"}]}`,
		map[string]string{"name": "admin"}))
	if w.Code != http.StatusOK {
		t.Fatalf("批量权限设置应成功, got=%d body=%s", w.Code, w.Body.String())
	}
	if len(store.lastPolicies) != 1 || store.lastRole != "admin" {
		t.Fatalf("权限去重或角色传递异常: role=%s policies=%+v", store.lastRole, store.lastPolicies)
	}
}
