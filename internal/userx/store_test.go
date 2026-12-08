package userx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"aggrelay/internal/rbac"
)

func rbacChange() rbac.Change {
	return rbac.Change{
		ActorTenant: testTenant, ActorID: testUser, ActorUsername: "alice",
		Action: "test.change", Resource: "user", Reason: "unit test", RequestID: "req-1",
	}
}

const (
	testTenant = "11111111-1111-1111-1111-111111111111"
	testUser   = "22222222-2222-2222-2222-222222222222"
)

func extensionRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"user_id", "tenant_id", "username", "display_name", "subject_type",
		"parent_user_id", "external_ref", "profile", "active_identity_count",
		"mfa_enabled", "created_at", "updated_at",
	}).AddRow(testUser, testTenant, "alice", "", "platform", "", "", []byte(`{}`),
		0, false, time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC())
}

func TestSetExtensionsCommitsWithAudit(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(extensionRows())
	mock.ExpectExec("UPDATE users SET subject_type").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(extensionRows())

	got, err := store.SetExtensions(context.Background(), testTenant, testUser,
		ExtensionsInput{SubjectType: "agent", Profile: map[string]any{"tier": "gold"}}, rbacChange())
	if err != nil {
		t.Fatalf("设置用户扩展失败: %v", err)
	}
	if got.UserID != testUser || got.SubjectType != "platform" {
		t.Fatalf("返回视图异常: %+v", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务顺序不符合预期: %v", err)
	}
}

func TestSetExtensionsRollsBackOnAuditFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id::text FROM users").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectQuery("SELECT user_id, tenant_id, username").
		WillReturnRows(extensionRows())
	mock.ExpectExec("UPDATE users SET subject_type").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").
		WillReturnError(errors.New("audit unavailable"))
	mock.ExpectRollback()

	if _, err := store.SetExtensions(context.Background(), testTenant, testUser,
		ExtensionsInput{SubjectType: "customer"}, rbacChange()); err == nil {
		t.Fatal("审计写入失败时业务变更必须整体回滚")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("缺少回滚: %v", err)
	}
}

func TestSetExtensionsRejectsInvalidSubjectAndCrossTenantParent(t *testing.T) {
	store := NewStore(nil, nil)
	if _, err := store.SetExtensions(context.Background(), testTenant, testUser,
		ExtensionsInput{SubjectType: "ghost"}, rbacChange()); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("未登记的主体类型必须被拒绝: %v", err)
	}
	if _, err := store.SetExtensions(context.Background(), testTenant, testUser,
		ExtensionsInput{SubjectType: "platform", ParentUserID: testUser}, rbacChange()); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("不能把用户设为自己的上级: %v", err)
	}
}

func TestResetMFACommitsWithAudit(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	// 视图无行时 scanMFA 返回空状态，审计仍记录重置动作。
	mock.ExpectQuery("SELECT user_id, tenant_id, enabled").
		WillReturnRows(sqlmock.NewRows([]string{
			"user_id", "tenant_id", "enabled", "confirmed_at", "last_verified_at",
			"has_pending", "pending_created_at", "failed_attempts", "locked_until",
			"recovery_codes_remaining", "created_at", "updated_at",
		}))
	mock.ExpectExec("DELETE FROM user_mfa").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE users SET security_epoch = security_epoch \\+ 1").
		WithArgs(testTenant, testUser).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO audit_logs").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if err := store.ResetMFA(context.Background(), testTenant, testUser, rbacChange()); err != nil {
		t.Fatalf("重置 MFA 失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("重置事务顺序不符合预期: %v", err)
	}
}

func TestVerifyLoginMFARejectsReusedChallenge(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT status FROM users").
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("active"))
	mock.ExpectQuery("SELECT COALESCE").
		WillReturnRows(sqlmock.NewRows([]string{
			"secret", "pending", "pending_at", "enabled", "failed", "locked",
			"recovery", "jti", "step",
		}).AddRow([]byte{}, []byte{}, nil, true, 0, nil, []byte(`[]`), "other-jti", int64(0)))
	mock.ExpectQuery("SELECT EXISTS").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	err = store.VerifyLoginMFA(context.Background(), testTenant, testUser,
		"reused-jti", "123456", "", time.Now())
	if !errors.Is(err, ErrChallengeUsed) {
		t.Fatalf("重复挑战票据必须被拒绝: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("缺少回滚: %v", err)
	}
}

func TestVerifyLoginMFARejectsUnavailableUserUnderLock(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT status FROM users").
		WithArgs(testTenant, testUser).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("disabled"))
	mock.ExpectRollback()

	err = store.VerifyLoginMFA(context.Background(), testTenant, testUser,
		"fresh-jti", "123456", "", time.Now())
	if !errors.Is(err, ErrUserUnavailable) {
		t.Fatalf("事务锁定后发现用户不可用必须拒绝登录: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("事务顺序不符合预期: %v", err)
	}
}

func TestCreateExternalIdentityRejectsUnknownProvider(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db, nil)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT EXISTS").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery("SELECT enabled FROM external_identity_providers").
		WillReturnRows(sqlmock.NewRows([]string{"enabled"}))
	mock.ExpectRollback()

	_, err = store.CreateExternalIdentity(context.Background(), testTenant, testUser,
		ExternalIdentityInput{Provider: "ghost", ProviderUserID: "u-1"}, rbacChange())
	if !errors.Is(err, ErrProviderUnknown) {
		t.Fatalf("未登记平台必须被拒绝: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("缺少回滚: %v", err)
	}
}
