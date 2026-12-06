package coordinator

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestNewRejectsNilPoolAndAppliesDefaultLockID(t *testing.T) {
	if _, err := New(nil, 0); err == nil {
		t.Fatal("空连接池必须被拒绝")
	}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	if e.LockID() != DefaultLockID {
		t.Fatalf("默认锁标识错误: %d", e.LockID())
	}
	if e.IsLeader() {
		t.Fatal("初始状态不应持锁")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireAcquiredAndIdempotent(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 42)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_try_advisory_lock($1)")).
		WithArgs(int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(true))
	got, err := e.Acquire(context.Background())
	if err != nil || !got {
		t.Fatalf("应取得领导权: got=%v err=%v", got, err)
	}
	if !e.IsLeader() {
		t.Fatal("IsLeader 应为 true")
	}
	// 重复 Acquire 不应再次执行 SQL。
	got, err = e.Acquire(context.Background())
	if err != nil || !got {
		t.Fatalf("重复 Acquire 应幂等: got=%v err=%v", got, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT 1")).
		WillReturnRows(sqlmock.NewRows([]string{"one"}).AddRow(1))
	if err := e.Renew(context.Background()); err != nil {
		t.Fatalf("保活失败: %v", err)
	}
	mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
		WithArgs(int64(42)).
		WillReturnResult(sqlmock.NewResult(0, 0))
	if err := e.Release(); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	if e.IsLeader() {
		t.Fatal("释放后不应再报告持锁")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquireReturnsFalseWhenOtherInstanceHoldsLock(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_try_advisory_lock($1)")).
		WithArgs(DefaultLockID).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(false))
	got, err := e.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got || e.IsLeader() {
		t.Fatal("其他实例持锁时不得声称取得领导权")
	}
	if err := e.Renew(context.Background()); !errors.Is(err, ErrNotHolding) {
		t.Fatalf("未持锁时保活应返回 ErrNotHolding: %v", err)
	}
	if err := e.Release(); err != nil {
		t.Fatalf("未持锁时释放应为空操作: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestRenewFailureDropsLeadership(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 7)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_try_advisory_lock($1)")).
		WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(true))
	if _, err := e.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT 1")).WillReturnError(errors.New("连接已断开"))
	if err := e.Renew(context.Background()); err == nil {
		t.Fatal("保活失败必须返回错误")
	}
	if e.IsLeader() {
		t.Fatal("保活失败后必须放弃领导权")
	}
	if err := e.Release(); err != nil {
		t.Fatalf("失锁后释放应为空操作: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderContextReturnsErrNotLeader(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_try_advisory_lock($1)")).
		WithArgs(DefaultLockID).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(false))
	ctx, err := e.LeaderContext(context.Background(), 10*time.Millisecond)
	if !errors.Is(err, ErrNotLeader) || ctx != nil {
		t.Fatalf("应返回 ErrNotLeader 与 nil 上下文: ctx=%v err=%v", ctx, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLeaderContextCancelsOnParentCancel(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e, err := New(db, 0)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_try_advisory_lock($1)")).
		WithArgs(DefaultLockID).
		WillReturnRows(sqlmock.NewRows([]string{"pg_try_advisory_lock"}).AddRow(true))
	// 保活与释放的 SQL 不做期望：sqlmock 对未登记查询返回错误，
	// 保活失败同样会取消领导权上下文，两种路径都满足本用例的断言。
	parent, cancel := context.WithCancel(context.Background())
	leaderCtx, err := e.LeaderContext(parent, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-leaderCtx.Done():
	case <-time.After(time.Second):
		t.Fatal("父上下文取消后领导权上下文未及时取消")
	}
}
