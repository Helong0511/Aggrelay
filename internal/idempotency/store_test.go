package idempotency

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	testTenant = "11111111-1111-1111-1111-111111111111"
	testUser   = "22222222-2222-2222-2222-222222222222"
	testRecord = "33333333-3333-3333-3333-333333333333"
	testScope  = "POST /api/v1/users"
	testKey    = "order-20261127-0001"
	testHash   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func newMockStore(t *testing.T) (*PostgresStore, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("创建 sqlmock 失败: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := NewPostgresStore(db)
	store.now = func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }
	return store, mock
}

func normalized(query string) string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(query), " "))
}

func validRecord(expiresAt time.Time) Record {
	return Record{
		ID:          testRecord,
		TenantID:    testTenant,
		Scope:       testScope,
		Key:         testKey,
		RequestHash: testHash,
		Status:      StatusInProgress,
		ExpiresAt:   expiresAt,
	}
}

func TestClaimInsertsNewRecord(t *testing.T) {
	store, mock := newMockStore(t)
	rec := validRecord(time.Date(2026, 11, 27, 12, 1, 0, 0, time.UTC))
	mock.ExpectExec(normalized(claimQuery)).
		WithArgs(rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt).
		WillReturnResult(sqlmock.NewResult(0, 1))

	existing, created, err := store.Claim(context.Background(), rec)
	if err != nil {
		t.Fatalf("占位失败: %v", err)
	}
	if !created || existing != nil {
		t.Fatalf("新键应占位成功，created=%v existing=%+v", created, existing)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestClaimReturnsExistingRecord(t *testing.T) {
	store, mock := newMockStore(t)
	rec := validRecord(time.Date(2026, 11, 27, 12, 1, 0, 0, time.UTC))
	mock.ExpectExec(normalized(claimQuery)).
		WithArgs(rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt).
		WillReturnResult(sqlmock.NewResult(0, 0))
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "scope", "idempotency_key", "request_hash", "status",
		"response_status", "response_content_type", "response_body", "expires_at",
	}).AddRow(testRecord, testTenant, testScope, testKey, testHash, StatusCompleted,
		int64(201), "application/json; charset=utf-8", []byte("{}"),
		time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC))
	mock.ExpectQuery(normalized(findQuery)).WithArgs(testTenant, testScope, testKey).WillReturnRows(rows)

	existing, created, err := store.Claim(context.Background(), rec)
	if err != nil {
		t.Fatalf("占位失败: %v", err)
	}
	if created || existing == nil {
		t.Fatalf("已存在键应返回原记录，created=%v", created)
	}
	if existing.Status != StatusCompleted || existing.ResponseStatus != 201 || string(existing.ResponseBody) != "{}" {
		t.Fatalf("原记录字段不匹配: %+v", existing)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestClaimReplacesExpiredRecord(t *testing.T) {
	store, mock := newMockStore(t)
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	rec := validRecord(now.Add(DefaultLease))
	mock.ExpectExec(normalized(claimQuery)).
		WithArgs(rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt).
		WillReturnResult(sqlmock.NewResult(0, 0))
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "scope", "idempotency_key", "request_hash", "status",
		"response_status", "response_content_type", "response_body", "expires_at",
	}).AddRow(testRecord, testTenant, testScope, testKey, testHash, StatusCompleted,
		nil, nil, nil, now.Add(-time.Minute))
	mock.ExpectQuery(normalized(findQuery)).WithArgs(testTenant, testScope, testKey).WillReturnRows(rows)
	mock.ExpectExec(normalized(deleteExpiredOneQuery)).
		WithArgs(testRecord, now).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(normalized(claimQuery)).
		WithArgs(rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt).
		WillReturnResult(sqlmock.NewResult(0, 1))

	_, created, err := store.Claim(context.Background(), rec)
	if err != nil {
		t.Fatalf("占位失败: %v", err)
	}
	if !created {
		t.Fatal("过期记录删除后应重新占位成功")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestClaimFailsWhenLeaseKeepsRacing(t *testing.T) {
	store, mock := newMockStore(t)
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	rec := validRecord(now.Add(DefaultLease))
	for i := 0; i < 2; i++ {
		mock.ExpectExec(normalized(claimQuery)).
			WithArgs(rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt).
			WillReturnResult(sqlmock.NewResult(0, 0))
		rows := sqlmock.NewRows([]string{
			"id", "tenant_id", "scope", "idempotency_key", "request_hash", "status",
			"response_status", "response_content_type", "response_body", "expires_at",
		}).AddRow(testRecord, testTenant, testScope, testKey, testHash, StatusInProgress,
			nil, nil, nil, now.Add(-time.Second))
		mock.ExpectQuery(normalized(findQuery)).WithArgs(testTenant, testScope, testKey).WillReturnRows(rows)
		mock.ExpectExec(normalized(deleteExpiredOneQuery)).
			WithArgs(testRecord, now).
			WillReturnResult(sqlmock.NewResult(0, 0))
	}

	if _, _, err := store.Claim(context.Background(), rec); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("持续竞争应返回 ErrLeaseLost, got %v", err)
	}
}

func TestClaimRejectsInvalidRecord(t *testing.T) {
	store, _ := newMockStore(t)
	cases := []struct {
		name   string
		mutate func(*Record)
	}{
		{name: "非法记录标识", mutate: func(r *Record) { r.ID = "bad" }},
		{name: "非法租户标识", mutate: func(r *Record) { r.TenantID = "bad" }},
		{name: "空 scope", mutate: func(r *Record) { r.Scope = " " }},
		{name: "空幂等键", mutate: func(r *Record) { r.Key = "" }},
		{name: "摘要长度错误", mutate: func(r *Record) { r.RequestHash = "short" }},
		{name: "状态非法", mutate: func(r *Record) { r.Status = StatusCompleted }},
		{name: "缺少过期时间", mutate: func(r *Record) { r.ExpiresAt = time.Time{} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := validRecord(time.Now())
			tc.mutate(&rec)
			if _, _, err := store.Claim(context.Background(), rec); !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("应返回 ErrInvalidRecord, got %v", err)
			}
		})
	}
}

func TestCompleteWritesSnapshot(t *testing.T) {
	store, mock := newMockStore(t)
	expires := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	mock.ExpectExec(normalized(completeQuery)).
		WithArgs(testRecord, StatusCompleted, 201, "application/json; charset=utf-8", []byte("{\"ok\":true}"), expires).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Complete(context.Background(), testRecord, 201,
		"application/json; charset=utf-8", []byte("{\"ok\":true}"), expires); err != nil {
		t.Fatalf("写回失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestCompleteReturnsLeaseLost(t *testing.T) {
	store, mock := newMockStore(t)
	expires := time.Now().Add(DefaultRetention)
	mock.ExpectExec(normalized(completeQuery)).WillReturnResult(sqlmock.NewResult(0, 0))

	if err := store.Complete(context.Background(), testRecord, 201, "", nil, expires); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("应返回 ErrLeaseLost, got %v", err)
	}
}

func TestCompleteRejectsInvalidStatus(t *testing.T) {
	store, _ := newMockStore(t)
	if err := store.Complete(context.Background(), testRecord, 0, "", nil, time.Now()); !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("非法状态码应返回 ErrInvalidRecord, got %v", err)
	}
	if err := store.Complete(context.Background(), "bad", 200, "", nil, time.Now()); !errors.Is(err, ErrInvalidRecord) {
		t.Fatalf("非法记录标识应返回 ErrInvalidRecord, got %v", err)
	}
}

func TestReleaseDeletesInProgress(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalized(releaseQuery)).WithArgs(testRecord).WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Release(context.Background(), testRecord); err != nil {
		t.Fatalf("释放失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestDeleteExpiredUsesLimit(t *testing.T) {
	store, mock := newMockStore(t)
	before := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	mock.ExpectExec(normalized(deleteExpiredQuery)).
		WithArgs(before, 100).
		WillReturnResult(sqlmock.NewResult(0, 3))

	removed, err := store.DeleteExpired(context.Background(), before, 100)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 3 {
		t.Fatalf("删除数量期望 3，实际 %d", removed)
	}
}

func TestQueriesEnforceTenantScope(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "scope = $2", "idempotency_key = $3"} {
		if !strings.Contains(findQuery, want) {
			t.Fatalf("查询必须包含 %q: %s", want, findQuery)
		}
	}
	if !strings.Contains(claimQuery, "ON CONFLICT (tenant_id, scope, idempotency_key) DO NOTHING") {
		t.Fatalf("占位必须依赖唯一约束: %s", claimQuery)
	}
}
