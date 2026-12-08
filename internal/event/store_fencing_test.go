package event

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestMarkDeliveredRejectsStaleLeaseToken(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPostgresStore(db)

	id := "11111111-1111-1111-1111-111111111111"
	oldLease := time.Now().UTC().Add(-time.Minute)
	mock.ExpectExec(`UPDATE sys_event_outbox`).
		WithArgs(id, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 0))

	err = store.MarkDelivered(context.Background(), id, oldLease)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("旧租约 fencing 必须返回 ErrConflict, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestMarkFailedRejectsStaleLeaseToken(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPostgresStore(db)

	id := "11111111-1111-1111-1111-111111111111"
	oldLease := time.Now().UTC().Add(-time.Minute)
	retryAt := time.Now().UTC().Add(time.Minute)
	mock.ExpectExec(`UPDATE sys_event_outbox`).
		WithArgs(id, StatusFailed, sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 0))

	err = store.MarkFailed(context.Background(), id, "boom", retryAt, oldLease, false)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("旧租约 fencing 必须返回 ErrConflict, got %v", err)
	}
}
