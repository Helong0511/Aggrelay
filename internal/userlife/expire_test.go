package userlife

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestReleaseExpiredFreezesUnfreezesMatches(t *testing.T) {
	t.Parallel()
	store, mock := newTestStore(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	mock.ExpectQuery(`SELECT tenant_id::text, id::text`).
		WithArgs(StatusFrozen, now, DefaultExpireBatch).
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "id"}).
			AddRow(testTenant, testUser))

	mock.ExpectBegin()
	expectTenantAndAccountLock(mock, StatusFrozen, nil, 3)
	mock.ExpectQuery(`UPDATE users SET`).
		WithArgs(
			testTenant, testUser, StatusActive, DefaultExpireReason, "source=scheduler.auto_unfreeze",
			nil, "", OperationUnfreeze,
		).
		WillReturnRows(accountRows(StatusActive, nil, 4))
	mock.ExpectExec(`INSERT INTO user_status_logs`).
		WithArgs(
			testTenant, testUser, StatusFrozen, StatusActive, OperationUnfreeze,
			"", "system.scheduler", DefaultExpireReason, "source=scheduler.auto_unfreeze",
			"", sqlmock.AnyArg(), "{}",
		).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	n, err := store.ReleaseExpiredFreezes(context.Background(), now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("released=%d want 1", n)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseExpiredFreezesEmpty(t *testing.T) {
	t.Parallel()
	store, mock := newTestStore(t)
	now := time.Now().UTC()
	mock.ExpectQuery(`SELECT tenant_id::text, id::text`).
		WithArgs(StatusFrozen, sqlmock.AnyArg(), 10).
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "id"}))
	n, err := store.ReleaseExpiredFreezes(context.Background(), now, 10)
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
}
