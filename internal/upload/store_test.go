package upload

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	testTenant   = "11111111-1111-1111-1111-111111111111"
	testUploader = "22222222-2222-2222-2222-222222222222"
	testUploadID = "33333333-3333-3333-3333-333333333333"
	testSHA256   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testOtherSHA = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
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

func normalize(query string) string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(query), " "))
}

func sessionRows(status string, expires time.Time) *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "tenant_id", "uploader_user_id", "file_name", "content_type", "size_bytes",
		"chunk_size", "chunk_count", "expected_sha256", "status", "created_at", "updated_at",
		"expires_at", "completed_file_id",
	}).AddRow(testUploadID, testTenant, testUploader, "report.bin", "application/octet-stream",
		10, 4, 3, "", status, time.Now(), time.Now(), expires, "")
}

func validSession() *Session {
	return &Session{
		ID:             testUploadID,
		TenantID:       testTenant,
		UploaderUserID: testUploader,
		FileName:       "report.bin",
		ContentType:    "application/octet-stream",
		SizeBytes:      10,
		ChunkSize:      4,
		ChunkCount:     3,
		Status:         StatusUploading,
		ExpiresAt:      time.Now().Add(time.Hour),
	}
}

func TestCreateValidatesArgumentsBeforeInsert(t *testing.T) {
	store, mock := newMockStore(t)

	invalid := validSession()
	invalid.Status = StatusCompleted
	if err := store.Create(context.Background(), invalid); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非 uploading 会话应被拒绝，实际: %v", err)
	}

	session := validSession()
	mock.ExpectExec(normalize(insertSessionQuery)).
		WithArgs(session.ID, session.TenantID, session.UploaderUserID, session.FileName,
			session.ContentType, session.SizeBytes, session.ChunkSize, session.ChunkCount, "", session.ExpiresAt).
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := store.Create(context.Background(), session); err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestGetMapsNoRowsToNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalize(findSessionQuery)).
		WithArgs(testTenant, testUploader, testUploadID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	if _, err := store.Get(context.Background(), testTenant, testUploader, testUploadID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未命中应返回 ErrNotFound，实际: %v", err)
	}
}

func TestAddPartReturnsExistingDigestOnConflict(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalize(addPartQuery)).
		WithArgs(testUploadID, 1, 4, testSHA256, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(normalize(findPartQuery)).
		WithArgs(testUploadID, 1, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"sha256"}).AddRow(testOtherSHA))

	created, existing, err := store.AddPart(context.Background(), testTenant, testUploadID, 1, 4, testSHA256)
	if err != nil {
		t.Fatalf("登记分片失败: %v", err)
	}
	if created || existing != testOtherSHA {
		t.Fatalf("冲突时应返回既有摘要，实际 created=%v sha=%s", created, existing)
	}
}

func TestAddPartRejectsExpiredOrNonUploadingSession(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalize(addPartQuery)).
		WithArgs(testUploadID, 1, 4, testSHA256, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(normalize(findPartQuery)).
		WithArgs(testUploadID, 1, testTenant).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(normalize(findSessionStatusQuery)).
		WithArgs(testUploadID, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"status", "valid"}).AddRow(StatusExpired, false))

	_, _, err := store.AddPart(context.Background(), testTenant, testUploadID, 1, 4, testSHA256)
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("过期会话登记分片应返回 ErrExpired, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestAddPartRejectsUploadingSessionPastDeadline(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalize(addPartQuery)).
		WithArgs(testUploadID, 1, 4, testSHA256, testTenant).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(normalize(findPartQuery)).
		WithArgs(testUploadID, 1, testTenant).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(normalize(findSessionStatusQuery)).
		WithArgs(testUploadID, testTenant).
		WillReturnRows(sqlmock.NewRows([]string{"status", "valid"}).AddRow(StatusUploading, false))

	_, _, err := store.AddPart(context.Background(), testTenant, testUploadID, 1, 4, testSHA256)
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("超过截止时间的 uploading 会话应返回 ErrExpired, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestMarkExpiredRequiresPastDeadline(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalize(markExpiredQuery)).
		WithArgs(testTenant, testUploadID).
		WillReturnResult(sqlmock.NewResult(0, 0))

	claimed, err := store.MarkExpired(context.Background(), testTenant, testUploadID)
	if err != nil {
		t.Fatalf("标记未到期会话不应报错: %v", err)
	}
	if claimed {
		t.Fatal("未到 expires_at 的会话不得被标记过期")
	}
	if !strings.Contains(markExpiredQuery, "expires_at <= now()") {
		t.Fatalf("MarkExpired SQL 必须在数据库内校验过期时间: %s", markExpiredQuery)
	}
}

func TestListExpiredIncludesPreviouslyExpiredSessions(t *testing.T) {
	store, mock := newMockStore(t)
	before := time.Now().UTC()
	mock.ExpectQuery(normalize(listExpiredQuery)).
		WithArgs(before, 10).
		WillReturnRows(sqlmock.NewRows([]string{"tenant_id", "id", "status"}).
			AddRow(testTenant, testUploadID, StatusExpired))

	items, err := store.ListExpired(context.Background(), before, 10)
	if err != nil {
		t.Fatalf("查询待清理会话失败: %v", err)
	}
	if len(items) != 1 || items[0].Status != StatusExpired {
		t.Fatalf("应返回已标记 expired 的会话供删盘重试: %+v", items)
	}
}

func TestBeginMergeRejectsNonUploadingState(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery(normalize(findSessionQuery)+" FOR UPDATE").
		WithArgs(testTenant, testUploader, testUploadID).
		WillReturnRows(sessionRows(StatusMerging, time.Now().Add(time.Hour)))
	mock.ExpectRollback()

	if _, err := store.BeginMerge(context.Background(), testTenant, testUploader, testUploadID); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("merging 状态应返回状态冲突，实际: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestBeginMergeRejectsExpiredSession(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectBegin()
	mock.ExpectQuery(normalize(findSessionQuery)+" FOR UPDATE").
		WithArgs(testTenant, testUploader, testUploadID).
		WillReturnRows(sessionRows(StatusUploading, time.Now().Add(-time.Minute)))
	mock.ExpectRollback()

	if _, err := store.BeginMerge(context.Background(), testTenant, testUploader, testUploadID); !errors.Is(err, ErrExpired) {
		t.Fatalf("过期会话应返回 ErrExpired，实际: %v", err)
	}
}

func TestListExpiredValidatesBatch(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.ListExpired(context.Background(), time.Now(), 0); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法批次应返回参数错误，实际: %v", err)
	}
}

func TestNormalizeSHA256RejectsInvalidDigest(t *testing.T) {
	if _, err := normalizeSHA256("xyz"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法摘要应返回参数错误，实际: %v", err)
	}
	if got, err := normalizeSHA256(strings.ToUpper(testSHA256)); err != nil || got != testSHA256 {
		t.Fatalf("摘要应归一化为小写，实际: %s %v", got, err)
	}
}
