package audit

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func newSecurityRecorder(t *testing.T) (*PostgresSecurityRecorder, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgresSecurityRecorder(db), mock
}

func normalizedSecurityInsert() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(insertSecurityQuery), " "))
}

func TestRecordSecurityEventWritesAnonymousFailure(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	mock.ExpectExec(normalizedSecurityInsert()).WithArgs(
		sqlmock.AnyArg(), nil, nil, EventAuthFailure, "GET", "/api/v1/auth/me",
		"invalid_token", "203.0.113.9", "agent", "req-1",
	).WillReturnResult(sqlmock.NewResult(0, 1))

	err := recorder.RecordSecurity(context.Background(), SecurityEvent{
		EventType: EventAuthFailure,
		Method:    "GET",
		Route:     "/api/v1/auth/me",
		Reason:    "invalid_token",
		ClientIP:  "203.0.113.9",
		UserAgent: "agent",
		RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("写入安全事件失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordSecurityEventWritesTenantScope(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	mock.ExpectExec(normalizedSecurityInsert()).WithArgs(
		"33333333-3333-3333-3333-333333333333", tenantID, userID, EventRateLimit,
		"POST", "/api/v1/auth/login", "rate_limit_exceeded", nil, "", "",
	).WillReturnResult(sqlmock.NewResult(0, 1))

	err := recorder.RecordSecurity(context.Background(), SecurityEvent{
		ID:        "33333333-3333-3333-3333-333333333333",
		TenantID:  tenantID,
		UserID:    userID,
		EventType: EventRateLimit,
		Method:    "POST",
		Route:     "/api/v1/auth/login",
		Reason:    "rate_limit_exceeded",
	})
	if err != nil {
		t.Fatalf("写入安全事件失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordSecurityEventRejectsInvalid(t *testing.T) {
	cases := []struct {
		name  string
		event SecurityEvent
	}{
		{name: "缺少事件类型"},
		{name: "未知事件类型", event: SecurityEvent{EventType: "unknown"}},
		{name: "非法租户", event: SecurityEvent{EventType: EventAuthFailure, TenantID: "bad"}},
		{name: "非法用户", event: SecurityEvent{EventType: EventAuthFailure, UserID: "bad"}},
		{name: "非法事件标识", event: SecurityEvent{ID: "bad", EventType: EventAuthFailure}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder, _ := newSecurityRecorder(t)
			if err := recorder.RecordSecurity(context.Background(), tc.event); !errors.Is(err, ErrInvalidSecurityEvent) {
				t.Fatalf("应返回 ErrInvalidSecurityEvent, got %v", err)
			}
		})
	}
}

func TestRecordSecurityEventTruncatesLongFields(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	mock.ExpectExec(normalizedSecurityInsert()).WithArgs(
		sqlmock.AnyArg(), nil, nil, EventAuthFailure, "GET", "/private",
		"missing_bearer", nil, strings.Repeat("a", 512), strings.Repeat("b", 128),
	).WillReturnResult(sqlmock.NewResult(0, 1))

	err := recorder.RecordSecurity(context.Background(), SecurityEvent{
		EventType: EventAuthFailure,
		Method:    "GET",
		Route:     "/private",
		Reason:    "missing_bearer",
		UserAgent: strings.Repeat("a", 600),
		RequestID: strings.Repeat("b", 200),
	})
	if err != nil {
		t.Fatalf("写入安全事件失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordSecurityEventDatabaseError(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	mock.ExpectExec(normalizedSecurityInsert()).WillReturnError(errors.New("connection reset"))

	if err := recorder.RecordSecurity(context.Background(), SecurityEvent{EventType: EventAuthFailure}); err == nil {
		t.Fatal("数据库错误应向上返回")
	}
}

func TestDeleteSecurityBeforeUsesLimit(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	before := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	mock.ExpectExec(regexp.QuoteMeta(strings.Join(strings.Fields(deleteSecurityQuery), " "))).
		WithArgs(before, 100).
		WillReturnResult(sqlmock.NewResult(0, 5))

	removed, err := recorder.DeleteBefore(context.Background(), before, 100)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 5 {
		t.Fatalf("删除数量期望 5，实际 %d", removed)
	}
}

func TestRunSecurityCleanupRunsImmediatelyAndStops(t *testing.T) {
	recorder, mock := newSecurityRecorder(t)
	mock.ExpectExec(regexp.QuoteMeta(strings.Join(strings.Fields(deleteSecurityQuery), " "))).
		WithArgs(sqlmock.AnyArg(), securityCleanupBatch).
		WillReturnResult(sqlmock.NewResult(0, 0))

	// 使用短超时上下文：启动时清理一次，随后等待 1 小时周期，直到上下文到期退出。
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	RunSecurityCleanup(ctx, recorder, time.Hour, DefaultSecurityRetention)

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("启动时应执行一次清理: %v", err)
	}
}
