package user

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
)

func newSessionMock(t *testing.T) (*SessionStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewSessionStore(db), mock
}

func TestSessionRegisterAndTouch(t *testing.T) {
	store, mock := newSessionMock(t)
	tenantID, userID := uuid.NewString(), uuid.NewString()
	sid := "session-12345678"
	expires := time.Now().UTC().Add(time.Hour)

	mock.ExpectExec(regexp.QuoteMeta(registerSessionQuery)).
		WithArgs(sqlmock.AnyArg(), tenantID, userID, sid, "203.0.113.10", "ua-test", expires).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.Register(context.Background(), tenantID, userID, sid,
		"203.0.113.10", "ua-test", expires); err != nil {
		t.Fatalf("登记会话失败: %v", err)
	}
	mock.ExpectExec(regexp.QuoteMeta(touchSessionQuery)).
		WithArgs(tenantID, userID, sid).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.TouchSession(context.Background(), tenantID, userID, sid); err != nil {
		t.Fatalf("刷新活跃时间失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRevokeUserWithEpochBumpsAndRevokesAtomically(t *testing.T) {
	store, mock := newSessionMock(t)
	tenantID, userID := uuid.NewString(), uuid.NewString()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT id::text FROM tenants WHERE id = \$1::uuid FOR UPDATE`).
		WithArgs(tenantID).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(tenantID))
	mock.ExpectQuery(`UPDATE users SET security_epoch`).
		WithArgs(tenantID, userID).WillReturnRows(sqlmock.NewRows([]string{"security_epoch"}).AddRow(int64(7)))
	mock.ExpectExec(regexp.QuoteMeta(revokeSessionsQuery)).
		WithArgs(tenantID, userID, nil, RevokeReasonForceLogout).
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectCommit()

	revoked, epoch, err := store.RevokeUserWithEpoch(context.Background(),
		tenantID, userID, RevokeReasonForceLogout)
	if err != nil || revoked != 3 || epoch != 7 {
		t.Fatalf("强制下线结果异常: revoked=%d epoch=%d err=%v", revoked, epoch, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestPresenceAggregatesActiveSessions(t *testing.T) {
	store, mock := newSessionMock(t)
	tenantID, u1, u2 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	// Presence 内部按 now.Add(-window) 生成 cutoff，使用 sqlmock.AnyArg 避免时钟微差。
	mock.ExpectQuery(regexp.QuoteMeta(presenceQuery)).
		WithArgs(tenantID, sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "last_seen_at", "client_ip"}).
			AddRow(u1, now, "203.0.113.1").
			AddRow(u2, now.Add(-time.Minute), "203.0.113.2").
			AddRow(u1, now.Add(-2*time.Minute), "203.0.113.3"))

	result, err := store.Presence(context.Background(), tenantID, []string{u1, u2}, now, DefaultOnlineWindow)
	if err != nil {
		t.Fatalf("聚合在线状态失败: %v", err)
	}
	if !result[u1].Online || result[u1].SessionCount != 2 || result[u1].LastSeenIP != "203.0.113.1" {
		t.Fatalf("u1 在线状态聚合错误: %+v", result[u1])
	}
	if !result[u2].Online || result[u2].SessionCount != 1 {
		t.Fatalf("u2 在线状态聚合错误: %+v", result[u2])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}
