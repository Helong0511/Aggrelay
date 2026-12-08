package rbac

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

var testTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

const (
	testTenant = "11111111-1111-4111-8111-111111111111"
	testUser   = "22222222-2222-4222-8222-222222222222"
)

func newMockStore(t *testing.T) (*Store, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewStore(db), mock
}

func q(sql string) string { return regexp.QuoteMeta(sql) }

func TestValidateRoleName(t *testing.T) {
	valid := []string{"admin", "ops.readonly", "team_1", "qa-lead"}
	for _, name := range valid {
		if !validRoleName(name) {
			t.Fatalf("合法角色名被拒绝: %s", name)
		}
	}
	invalid := []string{"", "Admin", "has space", "角色", "a/b", string(make([]byte, 65))}
	for _, name := range invalid {
		if validRoleName(name) {
			t.Fatalf("非法角色名被接受: %q", name)
		}
	}
}

func TestValidateUserInput(t *testing.T) {
	base := UserInput{Locale: "zh-CN", Timezone: "UTC", Status: "active"}
	if !validUserInput(base) {
		t.Fatal("合法用户设置被拒绝")
	}
	cases := []UserInput{
		{Locale: "zh-CN", Timezone: "UTC", Status: "deleted"},
		{Locale: "", Timezone: "UTC", Status: "active"},
		{Locale: "zh-CN", Timezone: "", Status: "active"},
		{Locale: "zh-CN", Timezone: "UTC", Status: "active", Email: "a\r\nb@example.com"},
		{Locale: "zh-CN", Timezone: "UTC", Status: "active", Notes: string(make([]byte, 2001))},
	}
	for i, in := range cases {
		if validUserInput(in) {
			t.Fatalf("第 %d 组非法用户设置被接受: %+v", i, in)
		}
	}
}

func TestMarshalSnapshotNeverLeaksNilAsLiteral(t *testing.T) {
	got, err := marshalSnapshot(nil)
	if err != nil || got != nil {
		t.Fatalf("nil 快照应为 SQL NULL, got=%v err=%v", got, err)
	}
	got, err = marshalSnapshot(map[string]string{"password": "***"})
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"password":"***"}` {
		t.Fatalf("快照序列化异常: %v", got)
	}
}

func TestScanUserParsesRolesJSON(t *testing.T) {
	store, mock := newMockStore(t)
	rows := sqlmock.NewRows([]string{
		"user_id", "tenant_id", "username", "display_name", "email", "phone",
		"locale", "timezone", "notes", "status", "must_change_password",
		"failed_login_attempts", "roles", "last_login_at", "password_changed_at",
		"created_at", "updated_at",
	}).AddRow(testUser, testTenant, "alice", "Alice", "", "", "zh-CN", "UTC", "",
		"active", false, 0, `["admin","member"]`, nil, nil, testTime, testTime)
	mock.ExpectQuery("SELECT user_id, tenant_id, username").WillReturnRows(rows)
	u, err := store.GetUser(context.Background(), testTenant, testUser)
	if err != nil {
		t.Fatalf("查询用户设置失败: %v", err)
	}
	if len(u.Roles) != 2 || u.Roles[0] != "admin" || u.Roles[1] != "member" {
		t.Fatalf("角色数组解析失败: %+v", u.Roles)
	}
	if u.LastLoginAt != nil {
		t.Fatal("NULL 时间不应被解析为非空值")
	}
}

// 批量设置用户角色必须在单事务内完成，并提交前后快照审计；
// 任一语句失败必须回滚，绝不允许出现「角色已清空但未写入新角色」的中间态。
func TestSetUserRolesCommitsAtomically(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT status = 'active' FROM users").
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
	mock.ExpectQuery("SELECT v1 FROM casbin_rule").
		WithArgs(testUser, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"v1"}).AddRow("viewer"))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WithArgs(testUser, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO casbin_rule").
		WithArgs(testUser, "admin", testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO casbin_rule").
		WithArgs(testUser, "member", testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("UPDATE casbin_policy_version").
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(int64(2)))
	mock.ExpectCommit()

	ch := Change{ActorTenant: testTenant, ActorID: testUser, Action: "admin.user.roles", Resource: "user"}
	err := store.SetUserRoles(context.Background(), testTenant, testUser, []string{"admin", "member"}, ch)
	if err != nil {
		t.Fatalf("批量设置角色失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务语句未按预期执行: %v", err)
	}
}

func TestSetUserRolesRollsBackOnAuditFailure(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT status = 'active' FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
	mock.ExpectQuery("SELECT v1 FROM casbin_rule").
		WillReturnRows(sqlmock.NewRows([]string{"v1"}))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").
		WillReturnError(errors.New("audit write failed"))
	mock.ExpectRollback()

	ch := Change{ActorTenant: testTenant, Action: "admin.user.roles", Resource: "user"}
	err := store.SetUserRoles(context.Background(), testTenant, testUser, []string{}, ch)
	if err == nil {
		t.Fatal("审计写入失败必须让整个事务失败")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("失败路径未按预期回滚: %v", err)
	}
}

func TestSetUserRolesRejectsRemovingLastAdmin(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT status = 'active' FROM users").
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"active"}).AddRow(true))
	mock.ExpectQuery("SELECT v1 FROM casbin_rule").
		WithArgs(testUser, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"v1"}).AddRow("admin"))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WithArgs(testUser, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT COUNT\\(DISTINCT u.id\\)::int").
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectRollback()

	err := store.SetUserRoles(context.Background(), testTenant, testUser, []string{},
		Change{ActorTenant: testTenant})
	if !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("撤掉最后一个超级管理员应返回 ErrLastAdmin，实际 %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("最后管理员保护未按预期回滚: %v", err)
	}
}

func userSettingsRows(roles string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"user_id", "tenant_id", "username", "display_name", "email", "phone",
		"locale", "timezone", "notes", "status", "must_change_password",
		"failed_login_attempts", "roles", "last_login_at", "password_changed_at",
		"created_at", "updated_at",
	}).AddRow(testUser, testTenant, "alice", "Alice", "", "", "zh-CN", "UTC", "",
		"active", false, 0, roles, nil, nil, testTime, testTime)
}

func TestUpdateUserRejectsDisablingLastAdmin(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT id::text FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(userSettingsRows(`["admin"]`))
	mock.ExpectExec("UPDATE users SET display_name").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT COUNT\\(DISTINCT u.id\\)::int").
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectRollback()

	in := UserInput{DisplayName: "Alice", Locale: "zh-CN", Timezone: "UTC", Status: "disabled"}
	_, err := store.UpdateUser(context.Background(), testTenant, testUser, in,
		Change{ActorTenant: testTenant})
	if !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("停用最后一个超级管理员应返回 ErrLastAdmin，实际 %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("最后管理员保护未按预期回滚: %v", err)
	}
}

func TestUpdateUserWithRolesCommitsAtomically(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT id::text FROM users").
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WithArgs(testTenant, testUser).
		WillReturnRows(userSettingsRows(`["viewer"]`))
	mock.ExpectQuery("SELECT EXISTS \\(SELECT 1 FROM roles").
		WithArgs(testTenant, "admin").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("UPDATE users SET display_name").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WithArgs(testUser, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO casbin_rule").
		WithArgs(testUser, "admin", testTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("UPDATE casbin_policy_version").
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(int64(2)))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WithArgs(testTenant, testUser).
		WillReturnRows(userSettingsRows(`["admin"]`))
	mock.ExpectCommit()

	in := UserInput{DisplayName: "Alice", Locale: "zh-CN", Timezone: "UTC", Status: "active"}
	ch := Change{ActorTenant: testTenant, ActorID: testUser, Action: "admin.user.update", Resource: "user"}
	got, err := store.UpdateUserWithRoles(context.Background(), testTenant, testUser, in, []string{"admin"}, ch)
	if err != nil {
		t.Fatalf("用户与角色一体更新失败: %v", err)
	}
	if len(got.Roles) != 1 || got.Roles[0] != "admin" {
		t.Fatalf("提交后角色不匹配: %+v", got.Roles)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务语句未按预期执行: %v", err)
	}
}

func TestUpdateUserWithRolesRejectsRemovingLastAdmin(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT id::text FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(userSettingsRows(`["admin"]`))
	mock.ExpectQuery("SELECT EXISTS \\(SELECT 1 FROM roles").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("UPDATE users SET display_name").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO casbin_rule").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT COUNT\\(DISTINCT u.id\\)::int").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(0))
	mock.ExpectRollback()

	in := UserInput{DisplayName: "Alice", Locale: "zh-CN", Timezone: "UTC", Status: "active"}
	_, err := store.UpdateUserWithRoles(context.Background(), testTenant, testUser, in,
		[]string{"viewer"}, Change{ActorTenant: testTenant})
	if !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("一体更新撤掉最后一个超级管理员应返回 ErrLastAdmin，实际 %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("最后管理员保护未按预期回滚: %v", err)
	}
}

func TestUpdateUserWithRolesRollsBackTogether(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM tenants").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery("SELECT id::text FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(userSettingsRows(`["viewer"]`))
	mock.ExpectQuery("SELECT EXISTS \\(SELECT 1 FROM roles").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("UPDATE users SET display_name").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("DELETE FROM casbin_rule WHERE ptype = 'g'").
		WillReturnError(errors.New("role write failed"))
	mock.ExpectRollback()

	in := UserInput{DisplayName: "Alice", Locale: "zh-CN", Timezone: "UTC", Status: "active"}
	_, err := store.UpdateUserWithRoles(context.Background(), testTenant, testUser, in,
		[]string{"admin"}, Change{ActorTenant: testTenant})
	if err == nil {
		t.Fatal("角色写入失败必须回滚用户设置")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("失败路径未按预期回滚: %v", err)
	}
}

func TestSetRolePermissionsRejectsGhostPolicies(t *testing.T) {
	store, _ := newMockStore(t)
	err := store.SetRolePermissions(context.Background(), testTenant, "admin",
		[]PolicyInput{{Object: "api/v1/files", Action: "GET"}}, Change{ActorTenant: testTenant})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("对象未以 / 开头应被拒绝, got=%v", err)
	}
	err = store.SetRolePermissions(context.Background(), testTenant, "Admin", nil, Change{})
	if !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法角色名应被拒绝, got=%v", err)
	}
}

func TestListAuditAppliesTenantAndFilters(t *testing.T) {
	store, mock := newMockStore(t)
	rows := sqlmock.NewRows([]string{
		"id", "action", "resource", "result", "reason", "actor_id",
		"actor_username", "target_type", "target_id", "request_id", "created_at",
	}).AddRow("33333333-3333-4333-8333-333333333333", "admin.user.update", "user",
		"success", "updated_user", testUser, "alice", "user", testUser, "rid-1", testTime)
	mock.ExpectQuery("FROM audit_logs").
		WithArgs(testTenant, "admin.user.update", "user", testUser, "", 51).
		WillReturnRows(rows)
	items, hasMore, err := store.ListAudit(context.Background(), testTenant, AuditQuery{
		Limit: 50, Action: "admin.user.update", TargetType: "user", TargetID: testUser,
	})
	if err != nil {
		t.Fatalf("查询审计失败: %v", err)
	}
	if len(items) != 1 || items[0].ActorUsername != "alice" || hasMore {
		t.Fatalf("审计结果异常: %+v hasMore=%v", items, hasMore)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("审计查询未带齐过滤参数: %v", err)
	}
}

func TestValidUUIDRejectsInjection(t *testing.T) {
	for _, raw := range []string{"", "tenant-1", "1 OR 1=1", "../../etc/passwd"} {
		if validUUID(raw) {
			t.Fatalf("非 UUID 被接受: %q", raw)
		}
	}
	if !validUUID(testTenant) {
		t.Fatal("合法 UUID 被拒绝")
	}
}

var _ = q
