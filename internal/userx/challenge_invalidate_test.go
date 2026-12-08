package userx

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestInvalidateLoginChallengesNoMFARow(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewStore(db, nil)

	tenantID := "11111111-1111-4111-8111-111111111111"
	userID := "22222222-2222-4222-8222-222222222222"
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE user_mfa`).
		WithArgs(userID, tenantID).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectCommit()

	if err := store.InvalidateLoginChallenges(context.Background(), tenantID, userID); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidateLoginChallengesWithMFARow(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewStore(db, nil)

	tenantID := "11111111-1111-4111-8111-111111111111"
	userID := "22222222-2222-4222-8222-222222222222"
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE user_mfa`).
		WithArgs(userID, tenantID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO user_mfa_challenge_jtis`).
		WithArgs(userID, tenantID, lifecycleRevokedJTI).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := store.InvalidateLoginChallenges(context.Background(), tenantID, userID); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
