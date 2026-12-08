package apiregistry

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestRevokeKeysForUserUpdatesOwnedActiveKeys(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewStore(db)
	tenantID := "11111111-1111-4111-8111-111111111111"
	userID := "22222222-2222-4222-8222-222222222222"
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE api_endpoint_keys
SET status = 'revoked'
WHERE tenant_id = $1::uuid
  AND owner_user_id = $2::uuid
  AND status = 'active'`)).
		WithArgs(tenantID, userID).
		WillReturnResult(sqlmock.NewResult(0, 2))

	n, err := store.RevokeKeysForUser(context.Background(), tenantID, userID)
	if err != nil {
		t.Fatalf("RevokeKeysForUser: %v", err)
	}
	if n != 2 {
		t.Fatalf("affected=%d want 2", n)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestIssueKeyRejectsInvalidOwner(t *testing.T) {
	store := NewStore(nil)
	_, _, err := store.IssueKey(context.Background(),
		"11111111-1111-4111-8111-111111111111", "demo", "not-a-uuid")
	if err != ErrInvalidArgument {
		t.Fatalf("期望 ErrInvalidArgument，得到 %v", err)
	}
}
