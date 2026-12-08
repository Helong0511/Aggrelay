package userlife

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCloseConfirmAnonymizesWhenEnabled(t *testing.T) {
	store, mock := newTestStore(t, WithAnonymizeOnClose(true))
	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusClosing, nil, 4)
	mock.ExpectQuery(`UPDATE users SET`).
		WithArgs(
			testTenant, testUser, StatusClosed, "风险核查需要", "",
			nil, testOperator, OperationCloseConfirm,
		).
		WillReturnRows(accountRows(StatusClosed, testNow, 5))
	mock.ExpectExec(`UPDATE users SET`).
		WithArgs(testTenant, testUser, closedDisplayName(testUser), closedPasswordPlaceholder).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO user_status_logs`).
		WithArgs(
			testTenant, testUser, StatusClosing, StatusClosed, OperationCloseConfirm,
			testOperator, "root", "风险核查需要", "", "", "req-1", sqlmock.AnyArg(),
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	account, err := store.Transition(context.Background(), validTransition(OperationCloseConfirm))
	if err != nil {
		t.Fatalf("确认注销失败: %v", err)
	}
	if account.Status != StatusClosed {
		t.Fatalf("status=%s", account.Status)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestClosedDisplayNameStablePrefix(t *testing.T) {
	name := closedDisplayName(testUser)
	if name[:7] != "closed_" {
		t.Fatalf("display=%q", name)
	}
	raw, err := json.Marshal(anonymizeMetadataFlag())
	if err != nil || string(raw) != `{"anonymized":true}` {
		t.Fatalf("metadata=%s err=%v", raw, err)
	}
}
