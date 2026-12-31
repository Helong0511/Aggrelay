package authz

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/casbin/casbin/v3/model"
)

func newMockAdapter(t *testing.T) (*SQLAdapter, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewSQLAdapter(context.Background(), db), mock
}

// normalize 将多行 SQL 折叠为单行并转义，供 sqlmock 以正则匹配。
func normalize(query string) string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(query), " "))
}

func policyRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}).
		AddRow("p", roleAdm, tenantA, objUser, "POST", "", "").
		AddRow("g", userOne, roleAdm, tenantA, "", "", "")
}

func expectVersionBump(mock sqlmock.Sqlmock, version int64) {
	mock.ExpectQuery(normalize(bumpPolicyVersionQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(version))
}

func TestNewWithAdapterLoadsPolicy(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).WillReturnRows(policyRows())

	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}

	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if !allowed {
		t.Fatal("已持久化的策略应生效")
	}

	// 跨租户不得复用同一角色绑定。
	allowed, err = enforcer.Authorize(context.Background(), tenantB, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("跨租户不得复用角色授权")
	}

	// 已授权动作不得泄漏到其他动作。
	allowed, err = enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("POST 权限不得用于 GET")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestNewWithAdapterEmptyPolicyDeniesByDefault(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))

	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("空策略不应导致构造失败: %v", err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "GET")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("空策略必须默认拒绝")
	}
}

func TestNewWithAdapterLoadError(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).WillReturnError(errors.New("connection reset"))

	if _, err := NewWithAdapter(adapter); err == nil {
		t.Fatal("加载策略失败时应返回错误")
	}
}

func TestGrantPermissionPersists(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(insertPolicyQuery)).
		WithArgs("p", roleAdm, tenantA, objUser, "POST", "", "").
		WillReturnResult(sqlmock.NewResult(1, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()

	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "POST"); err != nil {
		t.Fatalf("授予权限失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestGrantRolePersists(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(insertPolicyQuery)).
		WithArgs("g", userOne, roleAdm, tenantA, "", "", "").
		WillReturnResult(sqlmock.NewResult(1, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()

	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestPersistenceFailureLeavesMemoryUnchanged(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(insertPolicyQuery)).
		WithArgs("g", userOne, roleAdm, tenantA, "", "", "").
		WillReturnResult(sqlmock.NewResult(1, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()
	if err := enforcer.GrantRole(tenantA, userOne, roleAdm); err != nil {
		t.Fatalf("绑定角色失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(insertPolicyQuery)).
		WithArgs("p", roleAdm, tenantA, objUser, "POST", "", "").
		WillReturnError(errors.New("disk full"))
	mock.ExpectRollback()

	if err := enforcer.GrantPermission(tenantA, roleAdm, objUser, "POST"); err == nil {
		t.Fatal("持久化失败时应向上返回错误")
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("持久化失败时内存策略不应生效")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRevokePermissionPersists(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).WillReturnRows(policyRows())
	enforcer, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造授权器失败: %v", err)
	}

	wantQuery := `DELETE FROM casbin_rule WHERE ptype = $1 AND v0 = $2 AND v1 = $3 AND v2 = $4 AND v3 = $5`
	mock.ExpectBegin()
	mock.ExpectExec(normalize(wantQuery)).
		WithArgs("p", roleAdm, tenantA, objUser, "POST").
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()

	if err := enforcer.RevokePermission(tenantA, roleAdm, objUser, "POST"); err != nil {
		t.Fatalf("撤销权限失败: %v", err)
	}
	allowed, err := enforcer.Authorize(context.Background(), tenantA, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("撤销权限后不应再放行")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestSavePolicyWritesAllRules(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		t.Fatalf("加载模型失败: %v", err)
	}
	if err := m.AddPolicy("p", "p", []string{roleAdm, tenantA, objUser, "POST"}); err != nil {
		t.Fatalf("追加策略失败: %v", err)
	}
	if err := m.AddPolicy("g", "g", []string{userOne, roleAdm, tenantA}); err != nil {
		t.Fatalf("追加绑定失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(`DELETE FROM casbin_rule`)).WillReturnResult(sqlmock.NewResult(0, 0))
	// 批量 unnest 写入后，p/g 两组各一次 Exec，与策略条数无关。
	mock.ExpectExec(normalize(batchInsertPoliciesQuery)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec(normalize(batchInsertPoliciesQuery)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(2, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()

	if err := adapter.SavePolicy(m); err != nil {
		t.Fatalf("保存策略失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestSavePolicyRollsBackOnFailure(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		t.Fatalf("加载模型失败: %v", err)
	}
	if err := m.AddPolicy("p", "p", []string{roleAdm, tenantA, objUser, "POST"}); err != nil {
		t.Fatalf("追加策略失败: %v", err)
	}

	mock.ExpectBegin()
	mock.ExpectExec(normalize(`DELETE FROM casbin_rule`)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(normalize(batchInsertPoliciesQuery)).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnError(errors.New("insert failed"))
	mock.ExpectRollback()

	if err := adapter.SavePolicy(m); err == nil {
		t.Fatal("写入失败应返回错误")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRemoveFilteredPolicyBuildsCondition(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	wantQuery := `DELETE FROM casbin_rule WHERE ptype = $1 AND v2 = $2`
	mock.ExpectBegin()
	mock.ExpectExec(normalize(wantQuery)).
		WithArgs("g", tenantA).
		WillReturnResult(sqlmock.NewResult(0, 1))
	expectVersionBump(mock, 2)
	mock.ExpectCommit()

	if err := adapter.RemoveFilteredPolicy("g", "g", 2, tenantA); err != nil {
		t.Fatalf("按条件删除失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestBuildInsertArgsPadsAndRejectsOverflow(t *testing.T) {
	args, err := buildInsertArgs("p", []string{roleAdm, tenantA})
	if err != nil {
		t.Fatalf("构造参数失败: %v", err)
	}
	if len(args) != policyColumnCount+1 {
		t.Fatalf("参数数量应为 %d, got %d", policyColumnCount+1, len(args))
	}
	if args[0] != "p" || args[3] != "" {
		t.Fatalf("补齐结果不符合预期: %#v", args)
	}

	if _, err := buildInsertArgs("p", []string{"a", "b", "c", "d", "e", "f", "g"}); err == nil {
		t.Fatal("超过列数的策略应返回错误")
	}
}

func TestTwoEnforcersSyncRevokedPolicyFromVersion(t *testing.T) {
	adapter, mock := newMockAdapter(t)
	mock.ExpectQuery(normalize(loadPolicyQuery)).WillReturnRows(policyRows())
	first, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造实例 A 失败: %v", err)
	}
	mock.ExpectQuery(normalize(loadPolicyQuery)).WillReturnRows(policyRows())
	second, err := NewWithAdapter(adapter)
	if err != nil {
		t.Fatalf("构造实例 B 失败: %v", err)
	}

	wantDelete := `DELETE FROM casbin_rule WHERE ptype = $1 AND v0 = $2 AND v1 = $3 AND v2 = $4 AND v3 = $5`
	mock.ExpectBegin()
	mock.ExpectExec(normalize(wantDelete)).
		WithArgs("p", roleAdm, tenantA, objUser, "POST").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(normalize(bumpPolicyVersionQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(int64(2)))
	mock.ExpectCommit()
	if err := first.RevokePermission(tenantA, roleAdm, objUser, "POST"); err != nil {
		t.Fatalf("实例 A 撤权失败: %v", err)
	}

	mock.ExpectQuery(normalize(currentPolicyVersionQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"version"}).AddRow(int64(2)))
	mock.ExpectQuery(normalize(loadPolicyQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"ptype", "v0", "v1", "v2", "v3", "v4", "v5"}))
	if err := second.SyncFromDB(context.Background()); err != nil {
		t.Fatalf("实例 B 同步失败: %v", err)
	}
	allowed, err := second.Authorize(context.Background(), tenantA, userOne, objUser, "POST")
	if err != nil {
		t.Fatalf("实例 B 授权判定失败: %v", err)
	}
	if allowed {
		t.Fatal("实例 B 同步版本后必须看到实例 A 的撤权")
	}
}
