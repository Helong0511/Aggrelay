package userlife

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	testTenant   = "11111111-1111-4111-8111-111111111111"
	testUser     = "22222222-2222-4222-8222-222222222222"
	testOperator = "33333333-3333-4333-8333-333333333333"
)

var testNow = time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)

func newTestStore(t *testing.T, options ...Option) (*PostgresStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgresStore(db, options...), mock
}

func accountRows(status string, deletedAt any, epoch int64) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "tenant_id", "username", "status", "status_reason", "status_remark",
		"status_until", "status_changed_at", "status_changed_by", "close_requested_at",
		"close_requested_by", "locked_until", "deleted_at", "security_epoch",
		"must_change_password",
	}).AddRow(
		testUser, testTenant, "alice", status, "", "", nil, testNow, testOperator,
		nil, "", nil, deletedAt, epoch, false,
	)
}

func validTransition(operation string) TransitionInput {
	return TransitionInput{
		TenantID:         testTenant,
		UserID:           testUser,
		Operation:        operation,
		Reason:           "风险核查需要",
		Confirm:          true,
		ActorUserID:      testOperator,
		OperatorID:       testOperator,
		OperatorUsername: "root",
		RequestID:        "req-1",
		ActorIsAdmin:     true,
	}
}

func expectTenantAndAccountLock(mock sqlmock.Sqlmock, status string, deletedAt any, epoch int64) {
	mock.ExpectQuery(`SELECT id::text FROM tenants`).
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testTenant))
	mock.ExpectQuery(`SELECT id::text, tenant_id::text, username, status`).
		WithArgs(testTenant, testUser).
		WillReturnRows(accountRows(status, deletedAt, epoch))
}

func expectLastAdminAllowed(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(DISTINCT u.id) FROM users u")).
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
}

func TestTransitionFreezeUpdatesUserAndWritesLogAtomically(t *testing.T) {
	store, mock := newTestStore(t)
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusActive, nil, 7)
	expectLastAdminAllowed(mock)
	mock.ExpectQuery(`UPDATE users SET`).
		WithArgs(
			testTenant, testUser, StatusFrozen, "风险核查需要", "", nil,
			testOperator, OperationFreeze,
		).
		WillReturnRows(accountRows(StatusFrozen, nil, 8))
	mock.ExpectExec(`INSERT INTO user_status_logs`).
		WithArgs(
			testTenant, testUser, StatusActive, StatusFrozen, OperationFreeze,
			testOperator, "root", "风险核查需要", "", "", "req-1", "{}",
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	account, err := store.Transition(context.Background(), validTransition(OperationFreeze))
	if err != nil {
		t.Fatalf("冻结迁移失败: %v", err)
	}
	if account.Status != StatusFrozen || account.SecurityEpoch != 8 {
		t.Fatalf("迁移结果不正确: %+v", account)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务 SQL 不符合预期: %v", err)
	}
}

func TestTransitionRestoreClosedEntersPendingAndClearsDeletedAt(t *testing.T) {
	store, mock := newTestStore(t)
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusClosed, testNow, 4)
	mock.ExpectQuery(`UPDATE users SET`).
		WithArgs(
			testTenant, testUser, StatusPending, "风险核查需要", "", nil,
			testOperator, OperationRestoreClosed,
		).
		WillReturnRows(accountRows(StatusPending, nil, 5))
	mock.ExpectExec(`INSERT INTO user_status_logs`).
		WithArgs(
			testTenant, testUser, StatusClosed, StatusPending, OperationRestoreClosed,
			testOperator, "root", "风险核查需要", "", "", "req-1", "{}",
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	account, err := store.Transition(context.Background(), validTransition(OperationRestoreClosed))
	if err != nil {
		t.Fatalf("恢复已注销账户失败: %v", err)
	}
	if account.Status != StatusPending || account.DeletedAt != nil {
		t.Fatalf("已注销恢复必须进入 pending 并清除 deleted_at: %+v", account)
	}
}

func TestTransitionRejectsClosedViaOrdinaryRestore(t *testing.T) {
	store, mock := newTestStore(t)
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusClosed, testNow, 4)
	mock.ExpectRollback()

	_, err := store.Transition(context.Background(), validTransition(OperationRestore))
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("closed 普通恢复应被拒绝，实际 %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("非法路径不应写库: %v", err)
	}
}

func TestTransitionRejectsMissingReasonAndConfirmationBeforeTransaction(t *testing.T) {
	store, _ := newTestStore(t)
	input := validTransition(OperationFreeze)
	input.Reason = " 三 "
	if _, err := store.Transition(context.Background(), input); !errors.Is(err, ErrReasonRequired) {
		t.Fatalf("短原因应被拒绝，实际 %v", err)
	}
	input = validTransition(OperationFreeze)
	input.Confirm = false
	if _, err := store.Transition(context.Background(), input); !errors.Is(err, ErrConfirmationRequired) {
		t.Fatalf("未确认应被拒绝，实际 %v", err)
	}
}

func TestTransitionProtectsLastActiveAdmin(t *testing.T) {
	store, mock := newTestStore(t)
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusActive, nil, 1)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT COUNT(DISTINCT u.id) FROM users u")).
		WithArgs(testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	_, err := store.Transition(context.Background(), validTransition(OperationDisable))
	if !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("最后 active admin 应受保护，实际 %v", err)
	}
}

type blockingGuard struct{}

func (blockingGuard) Name() string { return "open_balance" }

func (blockingGuard) Check(
	context.Context, string, string,
) (CloseBlockers, error) {
	return CloseBlockers{
		Blocking: true,
		Items: []CloseBlockerItem{{
			Code: "open_balance", Message: "仍有未结余额", Ref: "balance-1",
		}},
	}, nil
}

func TestCloseRequestReturnsGuardBlockers(t *testing.T) {
	store, mock := newTestStore(t, WithCloseGuards(blockingGuard{}))
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusActive, nil, 1)
	expectLastAdminAllowed(mock)
	mock.ExpectRollback()

	_, err := store.Transition(context.Background(), validTransition(OperationCloseRequest))
	var blocked *CloseBlockedError
	if !errors.As(err, &blocked) || len(blocked.Blockers) != 1 ||
		blocked.Blockers[0].Code != "open_balance" {
		t.Fatalf("应返回结构化注销阻断项，实际 %#v", err)
	}
}

func TestNonAdminCannotRestrictAdminTarget(t *testing.T) {
	store, mock := newTestStore(t)
	input := validTransition(OperationFreeze)
	input.ActorIsAdmin = false
	input.ActorRoles = []string{"manager"}
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusActive, nil, 1)
	mock.ExpectQuery(`SELECT v1 FROM casbin_rule`).
		WithArgs(testUser, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"v1"}).AddRow("admin"))
	mock.ExpectRollback()

	if _, err := store.Transition(context.Background(), input); !errors.Is(err, ErrTargetAdmin) {
		t.Fatalf("非 admin 收紧 admin 目标应被拒绝，实际 %v", err)
	}
}

func TestTransitionRejectsSelfLockout(t *testing.T) {
	store, mock := newTestStore(t)
	input := validTransition(OperationFreeze)
	input.ActorUserID = testUser
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusActive, nil, 1)
	mock.ExpectRollback()

	if _, err := store.Transition(context.Background(), input); !errors.Is(err, ErrSelfLockout) {
		t.Fatalf("自我冻结应被拒绝，实际 %v", err)
	}
}

func TestBumpSecurityEpoch(t *testing.T) {
	store, mock := newTestStore(t)
	mock.ExpectExec(`UPDATE users SET security_epoch = security_epoch \+ 1`).
		WithArgs(testTenant, testUser).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.BumpSecurityEpoch(context.Background(), testTenant, testUser); err != nil {
		t.Fatalf("抬升安全纪元失败: %v", err)
	}
}
