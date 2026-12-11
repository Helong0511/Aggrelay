package user

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
)

func newMockStore(t *testing.T) (*PostgresStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgresStore(db), mock
}

func normalizedQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(findQuery), " "))
}

func TestFindByUsernameReturnsUser(t *testing.T) {
	store, mock := newMockStore(t)
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "username", "password_hash", "status", "security_epoch",
		"failed_login_attempts", "locked_until",
	}).AddRow("user-1", "tenant-1", "alice", "argon-hash", "active", int64(1), 2, nil)
	mock.ExpectQuery(normalizedQuery()).WithArgs("tenant-1", "alice").WillReturnRows(rows)

	u, err := store.FindByUsername(context.Background(), "tenant-1", "alice")
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if u.ID != "user-1" || u.TenantID != "tenant-1" || u.Username != "alice" || u.PasswordHash != "argon-hash" {
		t.Fatalf("用户字段不匹配: %+v", u)
	}
	if !u.Active() {
		t.Fatal("active 用户应允许登录")
	}
	if u.SecurityEpoch != 1 {
		t.Fatalf("安全纪元不匹配: %d", u.SecurityEpoch)
	}
	if u.FailedLoginAttempts != 2 || u.LockedUntil != nil {
		t.Fatalf("登录状态字段不匹配: %+v", u)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestFindByUsernameNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedQuery()).WithArgs("tenant-1", "ghost").WillReturnRows(sqlmock.NewRows(nil))

	if _, err := store.FindByUsername(context.Background(), "tenant-1", "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, got %v", err)
	}
}

func TestFindByUsernameQueryError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedQuery()).WithArgs("tenant-1", "alice").WillReturnError(errors.New("connection reset"))

	if _, err := store.FindByUsername(context.Background(), "tenant-1", "alice"); err == nil {
		t.Fatal("数据库错误应向上返回")
	}
}

func TestFindByUsernameRejectsEmptyArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.FindByUsername(context.Background(), " ", "alice"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("空租户应返回 ErrInvalidArgument, got %v", err)
	}
	if _, err := store.FindByUsername(context.Background(), "tenant-1", " "); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("空用户名应返回 ErrInvalidArgument, got %v", err)
	}
}

func TestIsLockedUsesFutureDeadline(t *testing.T) {
	future := time.Now().Add(time.Minute)
	past := time.Now().Add(-time.Minute)
	if !IsLocked(&User{Status: StatusActive, LockedUntil: &future}) {
		t.Fatal("锁定期限未到应视为锁定")
	}
	if IsLocked(&User{Status: StatusActive, LockedUntil: &past}) {
		t.Fatal("锁定期限已过不应继续锁定")
	}
	if IsLocked(nil) {
		t.Fatal("空用户不应视为锁定")
	}
}

func TestRecordLoginFailureUpdatesCounterAndLock(t *testing.T) {
	store, mock := newMockStore(t)
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	mock.ExpectExec("UPDATE users").
		WithArgs(tenantID, userID, MaxLoginFailures, LockDuration.Seconds()).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.RecordLoginFailure(context.Background(), tenantID, userID,
		MaxLoginFailures, LockDuration); err != nil {
		t.Fatalf("记录登录失败失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordLoginSuccessClearsLock(t *testing.T) {
	store, mock := newMockStore(t)
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	mock.ExpectExec("UPDATE users").
		WithArgs(tenantID, userID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.RecordLoginSuccess(context.Background(), tenantID, userID); err != nil {
		t.Fatalf("记录登录成功失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestFindQueryEnforcesTenantAndSoftDelete(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "username = $2", "deleted_at IS NULL"} {
		if !strings.Contains(findQuery, want) {
			t.Fatalf("查询必须包含 %q: %s", want, findQuery)
		}
	}
}

func normalizedCreateQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(createQuery), " "))
}

func validNewUser() *User {
	return &User{
		ID:           "33333333-3333-3333-3333-333333333333",
		TenantID:     "11111111-1111-1111-1111-111111111111",
		Username:     "alice",
		PasswordHash: "argon-hash",
		Status:       StatusActive,
	}
}

func TestCreateInsertsUser(t *testing.T) {
	store, mock := newMockStore(t)
	u := validNewUser()
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(u.TenantID, u.Username, "").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(normalizedCreateQuery()).
		WithArgs(u.ID, u.TenantID, u.Username, u.PasswordHash, u.Status).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Create(context.Background(), u); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestDisableMarksUserDisabled(t *testing.T) {
	store, mock := newMockStore(t)
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	mock.ExpectExec(`UPDATE users SET status = 'disabled'`).
		WithArgs(tenantID, userID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Disable(context.Background(), tenantID, userID); err != nil {
		t.Fatalf("禁用用户失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestDisableNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	mock.ExpectExec(`UPDATE users SET status = 'disabled'`).
		WithArgs(tenantID, userID).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := store.Disable(context.Background(), tenantID, userID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("影响行数为 0 应返回 ErrNotFound, got %v", err)
	}
}

func TestCheckRejectsDisabledUser(t *testing.T) {
	store, mock := newMockStore(t)
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	mock.ExpectQuery(`SELECT u.security_epoch, u.status`).
		WithArgs(tenantID, userID).
		WillReturnRows(sqlmock.NewRows([]string{"security_epoch", "status", "tenant_active"}).
			AddRow(int64(1), "disabled", true))

	if err := store.Check(context.Background(), tenantID, userID, 1); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("停用用户的令牌应失效，实际 %v", err)
	}
}

func TestCheckRejectsAllNonActiveLifecycleStatuses(t *testing.T) {
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	for _, status := range []string{
		StatusPending, StatusFrozen, StatusDisabled, StatusClosing, StatusClosed, StatusLocked,
	} {
		t.Run(status, func(t *testing.T) {
			store, mock := newMockStore(t)
			mock.ExpectQuery(`SELECT u.security_epoch, u.status`).
				WithArgs(tenantID, userID).
				WillReturnRows(sqlmock.NewRows([]string{"security_epoch", "status", "tenant_active"}).
					AddRow(int64(3), status, true))
			if err := store.Check(context.Background(), tenantID, userID, 3); !errors.Is(err, ErrSessionInvalid) {
				t.Fatalf("status=%s 应拒绝会话，实际 %v", status, err)
			}
		})
	}
}

func TestCheckRejectsOldEpochAndAllowsCurrent(t *testing.T) {
	tenantID := "11111111-1111-1111-1111-111111111111"
	userID := "22222222-2222-2222-2222-222222222222"
	t.Run("旧令牌", func(t *testing.T) {
		store, mock := newMockStore(t)
		mock.ExpectQuery(`SELECT u.security_epoch, u.status`).
			WithArgs(tenantID, userID).
			WillReturnRows(sqlmock.NewRows([]string{"security_epoch", "status", "tenant_active"}).
				AddRow(int64(2), "active", true))
		if err := store.Check(context.Background(), tenantID, userID, 1); !errors.Is(err, ErrSessionInvalid) {
			t.Fatalf("旧安全纪元应失效，实际 %v", err)
		}
	})
	t.Run("当前令牌", func(t *testing.T) {
		store, mock := newMockStore(t)
		mock.ExpectQuery(`SELECT u.security_epoch, u.status`).
			WithArgs(tenantID, userID).
			WillReturnRows(sqlmock.NewRows([]string{"security_epoch", "status", "tenant_active"}).
				AddRow(int64(2), "active", true))
		if err := store.Check(context.Background(), tenantID, userID, 2); err != nil {
			t.Fatalf("当前安全纪元应放行，实际 %v", err)
		}
	})
}

func TestCreateMapsUniqueViolationToConflict(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(normalizedCreateQuery()).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnError(&pgconn.PgError{Code: "23505"})

	if err := store.Create(context.Background(), validNewUser()); !errors.Is(err, ErrConflict) {
		t.Fatalf("唯一约束冲突应返回 ErrConflict，实际 %v", err)
	}
}

func TestCreateReturnsDatabaseError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectExec(normalizedCreateQuery()).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnError(errors.New("connection reset"))

	err := store.Create(context.Background(), validNewUser())
	if err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("数据库错误应原样上抛，实际 %v", err)
	}
}

func TestCreateRejectsClosedUsername(t *testing.T) {
	store, mock := newMockStore(t)
	u := validNewUser()
	mock.ExpectQuery(`SELECT EXISTS`).
		WithArgs(u.TenantID, u.Username, "").
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	if err := store.Create(context.Background(), u); !errors.Is(err, ErrClosedIdentity) {
		t.Fatalf("已注销用户名应拒绝再次创建，实际 %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestCreateRejectsInvalidUser(t *testing.T) {
	store, _ := newMockStore(t)

	cases := map[string]func(*User){
		"空用户":    func(u *User) { *u = User{} },
		"非法用户标识": func(u *User) { u.ID = "not-a-uuid" },
		"非法租户标识": func(u *User) { u.TenantID = "not-a-uuid" },
		"空用户名":   func(u *User) { u.Username = " " },
		"空哈希":    func(u *User) { u.PasswordHash = "" },
		"非法状态":   func(u *User) { u.Status = "unknown" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			u := validNewUser()
			mutate(u)
			if err := store.Create(context.Background(), u); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("应返回 ErrInvalidArgument，实际 %v", err)
			}
		})
	}

	if err := store.Create(context.Background(), nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("nil 用户应返回 ErrInvalidArgument，实际 %v", err)
	}
}

func TestValidateCreateSupportsLifecycleStatuses(t *testing.T) {
	for _, status := range []string{
		StatusActive, StatusPending, StatusFrozen, StatusDisabled,
		StatusClosing, StatusClosed, StatusLocked,
	} {
		u := validNewUser()
		u.Status = status
		if err := validateCreate(u); err != nil {
			t.Fatalf("生命周期状态 %q 应受支持: %v", status, err)
		}
	}
}
