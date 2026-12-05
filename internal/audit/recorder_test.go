package audit

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	tenantID = "11111111-1111-1111-1111-111111111111"
	userID   = "22222222-2222-2222-2222-222222222222"
)

func newRecorder(t *testing.T) (*PostgresRecorder, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgresRecorder(db), mock
}

func normalizedInsert() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(insertQuery), " "))
}

func TestRecordWritesEvent(t *testing.T) {
	recorder, mock := newRecorder(t)
	mock.ExpectExec(normalizedInsert()).WithArgs(
		sqlmock.AnyArg(), tenantID, userID, ActionLogin, ResourceSession,
		ResultSuccess, "", "203.0.113.9", "agent", "req-1",
	).WillReturnResult(sqlmock.NewResult(0, 1))

	err := recorder.Record(context.Background(), Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    ActionLogin,
		Resource:  ResourceSession,
		Result:    ResultSuccess,
		ClientIP:  "203.0.113.9",
		UserAgent: "agent",
		RequestID: "req-1",
	})
	if err != nil {
		t.Fatalf("写入审计失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordAllowsAnonymousFailure(t *testing.T) {
	recorder, mock := newRecorder(t)
	mock.ExpectExec(normalizedInsert()).WithArgs(
		sqlmock.AnyArg(), tenantID, nil, ActionLogin, ResourceSession,
		ResultFailure, "invalid_credentials", nil, "", "",
	).WillReturnResult(sqlmock.NewResult(0, 1))

	err := recorder.Record(context.Background(), Event{
		TenantID: tenantID,
		Action:   ActionLogin,
		Resource: ResourceSession,
		Result:   ResultFailure,
		Reason:   "invalid_credentials",
	})
	if err != nil {
		t.Fatalf("写入匿名失败审计失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordTruncatesLongFieldsByRune(t *testing.T) {
	recorder, mock := newRecorder(t)
	agent := strings.Repeat("中", 600)
	requestID := strings.Repeat("r", 200)
	mock.ExpectExec(normalizedInsert()).WithArgs(
		sqlmock.AnyArg(), tenantID, nil, ActionLogin, ResourceSession,
		ResultFailure, "", nil, strings.Repeat("中", 512), strings.Repeat("r", 128),
	).WillReturnResult(sqlmock.NewResult(0, 1))

	if err := recorder.Record(context.Background(), Event{
		TenantID:  tenantID,
		Action:    ActionLogin,
		Resource:  ResourceSession,
		Result:    ResultFailure,
		UserAgent: agent,
		RequestID: requestID,
	}); err != nil {
		t.Fatalf("写入审计失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRecordRejectsInvalidEvent(t *testing.T) {
	recorder, _ := newRecorder(t)
	cases := []Event{
		{Action: ActionLogin, Result: ResultSuccess},
		{TenantID: tenantID, Result: ResultSuccess},
		{TenantID: tenantID, Action: ActionLogin, Result: "unknown"},
		{TenantID: "tenant-a", Action: ActionLogin, Result: ResultSuccess},
		{TenantID: tenantID, UserID: "user-a", Action: ActionLogin, Result: ResultSuccess},
	}
	for _, event := range cases {
		if err := recorder.Record(context.Background(), event); !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("非法事件应被拒绝: %+v, got %v", event, err)
		}
	}
}

func TestRecordReturnsDatabaseError(t *testing.T) {
	recorder, mock := newRecorder(t)
	mock.ExpectExec(normalizedInsert()).WillReturnError(errors.New("connection reset"))

	err := recorder.Record(context.Background(), Event{
		TenantID: tenantID,
		Action:   ActionLogin,
		Result:   ResultSuccess,
	})
	if err == nil {
		t.Fatal("数据库错误应向上返回")
	}
}
