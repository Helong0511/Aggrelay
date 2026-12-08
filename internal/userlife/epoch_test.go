package userlife

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

// 冻结后必须抬升 security_epoch：中间件按 sev 校验，旧 JWT 立即失效（多实例共享 DB 即可生效）。
func TestFreezeBumpsSecurityEpoch(t *testing.T) {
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
			testOperator, "root", "风险核查需要", "", "", "req-1", sqlmock.AnyArg(),
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	account, err := store.Transition(context.Background(), validTransition(OperationFreeze))
	if err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if account.SecurityEpoch != 8 {
		t.Fatalf("security_epoch=%d want 8（旧 sev=7 的 Token 必须失效）", account.SecurityEpoch)
	}
}
