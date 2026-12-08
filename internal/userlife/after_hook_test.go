package userlife

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestAfterTransitionHookRunsAfterCommit(t *testing.T) {
	var calls atomic.Int32
	store, mock := newTestStore(t, WithAfterTransition(
		func(_ context.Context, tenantID, userID, operation string, account *Account) error {
			calls.Add(1)
			if tenantID != testTenant || userID != testUser || operation != OperationFreeze {
				t.Fatalf("钩子参数不正确: tenant=%s user=%s op=%s", tenantID, userID, operation)
			}
			if account == nil || account.Status != StatusFrozen {
				t.Fatalf("钩子账户不正确: %+v", account)
			}
			return nil
		},
	))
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
	if account.Status != StatusFrozen {
		t.Fatalf("迁移结果不正确: %+v", account)
	}
	if calls.Load() != 1 {
		t.Fatalf("后置钩子调用次数=%d want 1", calls.Load())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务 SQL 不符合预期: %v", err)
	}
}

func TestAfterTransitionHookErrorDoesNotFailTransition(t *testing.T) {
	store, mock := newTestStore(t, WithAfterTransition(
		func(context.Context, string, string, string, *Account) error {
			return errors.New("副作用故意失败")
		},
	))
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
		t.Fatalf("钩子失败不应导致迁移失败: %v", err)
	}
	if account.Status != StatusFrozen {
		t.Fatalf("迁移结果不正确: %+v", account)
	}
}
