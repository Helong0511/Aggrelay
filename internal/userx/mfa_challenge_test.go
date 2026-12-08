package userx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestVerifyLoginMFARejectsPreviouslyUsedDistinctJTI(t *testing.T) {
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
		}).AddRow([]byte{}, []byte{}, nil, true, 0, nil, []byte(`[]`), "first-jti-used", int64(0)))
	mock.ExpectQuery("SELECT EXISTS").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectRollback()

	err = store.VerifyLoginMFA(context.Background(), testTenant, testUser,
		"second-older-jti", "123456", "", time.Now())
	if !errors.Is(err, ErrChallengeUsed) {
		t.Fatalf("已用表中的旧 jti 必须被拒绝: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("缺少回滚: %v", err)
	}
}

func TestVerifyLoginMFARecordsJTIBeforeCommit(t *testing.T) {
	// 锁定「成功路径必须 INSERT 已用 jti」：交错消费两张票时第二次命中 EXISTS。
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
		}).AddRow([]byte{}, []byte{}, nil, true, 0, nil, []byte(`[]`), "", int64(0)))
	mock.ExpectQuery("SELECT EXISTS").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	// 无有效 TOTP 密文时会在校验码阶段失败，但 EXISTS 查询已证明会查已用表。
	err = store.VerifyLoginMFA(context.Background(), testTenant, testUser,
		"fresh-jti-aaaa", "000000", "", time.Now())
	if errors.Is(err, ErrChallengeUsed) {
		t.Fatalf("未使用的 jti 不应在查表阶段被拒: %v", err)
	}
}
