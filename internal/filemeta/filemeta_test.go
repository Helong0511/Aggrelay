package filemeta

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

const (
	testTenant    = "11111111-1111-1111-1111-111111111111"
	testUploader  = "22222222-2222-2222-2222-222222222222"
	testFileID    = "33333333-3333-3333-3333-333333333333"
	testObjectKey = "11111111-1111-1111-1111-111111111111/202611/44444444-4444-4444-4444-444444444444"
	testSHA256    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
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

func normalizedInsertQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(insertQuery), " "))
}

func normalizedHashQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(findHashQuery), " "))
}

func normalizedListQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(listQuery), " "))
}

func normalizedListAfterQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(listAfterQuery), " "))
}

func normalizedMarkDeletedQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(markDeletedQuery), " "))
}

func normalizedRestoreQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(restoreQuery), " "))
}

func metaRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{
		"id", "tenant_id", "uploader_user_id", "file_name", "object_key",
		"sha256", "size_bytes", "content_type", "status", "created_at",
	})
}

func validMeta() *FileMeta {
	return &FileMeta{
		ID:             testFileID,
		TenantID:       testTenant,
		UploaderUserID: testUploader,
		FileName:       "设计图.png",
		ObjectKey:      testObjectKey,
		SHA256:         testSHA256,
		SizeBytes:      1024,
		ContentType:    "image/png",
		Status:         StatusActive,
	}
}

func TestInsertWritesMetadata(t *testing.T) {
	store, mock := newMockStore(t)
	m := validMeta()
	mock.ExpectExec(normalizedInsertQuery()).
		WithArgs(m.ID, m.TenantID, m.UploaderUserID, m.FileName, m.ObjectKey,
			m.SHA256, m.SizeBytes, m.ContentType, m.Status).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Insert(context.Background(), m); err != nil {
		t.Fatalf("写入元数据失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestInsertRejectsInvalidMeta(t *testing.T) {
	store, _ := newMockStore(t)

	cases := map[string]func(*FileMeta){
		"空元数据":    func(m *FileMeta) { *m = FileMeta{} },
		"非法文件标识":  func(m *FileMeta) { m.ID = "not-a-uuid" },
		"非法租户标识":  func(m *FileMeta) { m.TenantID = "not-a-uuid" },
		"非法上传者标识": func(m *FileMeta) { m.UploaderUserID = "not-a-uuid" },
		"空展示名":    func(m *FileMeta) { m.FileName = " " },
		"空对象键":    func(m *FileMeta) { m.ObjectKey = " " },
		"空内容类型":   func(m *FileMeta) { m.ContentType = " " },
		"摘要长度不足":  func(m *FileMeta) { m.SHA256 = "abc" },
		"负文件大小":   func(m *FileMeta) { m.SizeBytes = -1 },
		"非法状态":    func(m *FileMeta) { m.Status = "deleted" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := validMeta()
			mutate(m)
			if err := store.Insert(context.Background(), m); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("应返回 ErrInvalidArgument，实际 %v", err)
			}
		})
	}

	if err := store.Insert(context.Background(), nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("nil 元数据应返回 ErrInvalidArgument，实际 %v", err)
	}
}

func TestInsertMapsUniqueViolationToConflict(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedInsertQuery()).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnError(&pgconn.PgError{Code: "23505"})

	if err := store.Insert(context.Background(), validMeta()); !errors.Is(err, ErrConflict) {
		t.Fatalf("唯一约束冲突应返回 ErrConflict，实际 %v", err)
	}
}

func TestInsertReturnsDatabaseError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedInsertQuery()).
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(),
			sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg()).
		WillReturnError(errors.New("connection reset"))

	if err := store.Insert(context.Background(), validMeta()); err == nil || errors.Is(err, ErrConflict) {
		t.Fatalf("数据库错误应原样上抛，实际 %v", err)
	}
}

func TestGetByTenantAndIDReturnsMeta(t *testing.T) {
	store, mock := newMockStore(t)
	created := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "uploader_user_id", "file_name", "object_key",
		"sha256", "size_bytes", "content_type", "status", "created_at",
	}).AddRow(testFileID, testTenant, testUploader, "设计图.png", testObjectKey,
		testSHA256, 1024, "image/png", StatusActive, created)
	mock.ExpectQuery(normalizedQuery()).WithArgs(testTenant, testFileID).WillReturnRows(rows)

	m, err := store.GetByTenantAndID(context.Background(), testTenant, testFileID)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if m.ID != testFileID || m.TenantID != testTenant || m.FileName != "设计图.png" ||
		m.ObjectKey != testObjectKey || m.SHA256 != testSHA256 || m.SizeBytes != 1024 {
		t.Fatalf("元数据字段不匹配: %+v", m)
	}
	if m.CreatedAt.IsZero() {
		t.Fatal("created_at 应被扫描")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestGetByTenantAndIDNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedQuery()).WithArgs(testTenant, testFileID).
		WillReturnRows(sqlmock.NewRows(nil))

	if _, err := store.GetByTenantAndID(context.Background(), testTenant, testFileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, got %v", err)
	}
}

func TestGetByTenantAndIDRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.GetByTenantAndID(context.Background(), " ", testFileID); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("空租户应返回 ErrInvalidArgument, got %v", err)
	}
	if _, err := store.GetByTenantAndID(context.Background(), testTenant, "not-a-uuid"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法文件标识应返回 ErrInvalidArgument, got %v", err)
	}
}

func TestGetQueryEnforcesTenantFilter(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "id = $2::uuid"} {
		if !strings.Contains(findQuery, want) {
			t.Fatalf("查询必须包含 %q: %s", want, findQuery)
		}
	}
}

func TestGetByTenantUploaderAndHashReturnsLatest(t *testing.T) {
	store, mock := newMockStore(t)
	created := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "uploader_user_id", "file_name", "object_key",
		"sha256", "size_bytes", "content_type", "status", "created_at",
	}).AddRow(testFileID, testTenant, testUploader, "设计图.png", testObjectKey,
		testSHA256, 1024, "image/png", StatusActive, created)
	mock.ExpectQuery(normalizedHashQuery()).
		WithArgs(testTenant, testUploader, testSHA256).WillReturnRows(rows)

	m, err := store.GetByTenantUploaderAndHash(context.Background(), testTenant, testUploader, testSHA256)
	if err != nil {
		t.Fatalf("按摘要查询失败: %v", err)
	}
	if m.ID != testFileID || m.TenantID != testTenant || m.UploaderUserID != testUploader {
		t.Fatalf("元数据字段不匹配: %+v", m)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestGetByTenantUploaderAndHashNormalizesDigest(t *testing.T) {
	store, mock := newMockStore(t)
	rows := sqlmock.NewRows([]string{
		"id", "tenant_id", "uploader_user_id", "file_name", "object_key",
		"sha256", "size_bytes", "content_type", "status", "created_at",
	}).AddRow(testFileID, testTenant, testUploader, "设计图.png", testObjectKey,
		testSHA256, 1024, "image/png", StatusActive, time.Now())
	// 传入大写与两侧空白，应归一化为小写后作为查询参数。
	mock.ExpectQuery(normalizedHashQuery()).
		WithArgs(testTenant, testUploader, testSHA256).WillReturnRows(rows)

	if _, err := store.GetByTenantUploaderAndHash(context.Background(),
		" "+testTenant+" ", testUploader, "  "+strings.ToUpper(testSHA256)+"  "); err != nil {
		t.Fatalf("归一化后查询应成功: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestGetByTenantUploaderAndHashNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedHashQuery()).
		WithArgs(testTenant, testUploader, testSHA256).
		WillReturnRows(sqlmock.NewRows(nil))

	if _, err := store.GetByTenantUploaderAndHash(context.Background(),
		testTenant, testUploader, testSHA256); !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound, got %v", err)
	}
}

func TestGetByTenantUploaderAndHashRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	cases := map[string][3]string{
		"非法租户":    {"not-a-uuid", testUploader, testSHA256},
		"非法上传者":   {"", testUploader, testSHA256},
		"摘要过短":    {testTenant, testUploader, "abc"},
		"摘要非十六进制": {testTenant, testUploader, strings.Repeat("z", 64)},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.GetByTenantUploaderAndHash(context.Background(),
				args[0], args[1], args[2]); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("应返回 ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestHashQueryEnforcesTenantAndUploaderFilters(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "uploader_user_id = $2::uuid",
		"sha256 = $3", "status = 'active'"} {
		if !strings.Contains(findHashQuery, want) {
			t.Fatalf("秒传查询必须包含 %q: %s", want, findHashQuery)
		}
	}
}

func TestListByTenantReturnsActiveMetas(t *testing.T) {
	store, mock := newMockStore(t)
	created := time.Date(2026, 11, 27, 14, 0, 0, 0, time.UTC)
	rows := metaRows().
		AddRow(testFileID, testTenant, testUploader, "设计图.png", testObjectKey,
			testSHA256, 1024, "image/png", StatusActive, created).
		AddRow("44444444-4444-4444-4444-444444444444", testTenant, testUploader, "b.txt",
			testObjectKey+"-b", testSHA256, 32, "text/plain", StatusActive, created)
	mock.ExpectQuery(normalizedListQuery()).WithArgs(testTenant, "", "", 3).WillReturnRows(rows)

	metas, err := store.ListByTenant(context.Background(), testTenant, ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("查询列表失败: %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("应返回 2 条记录，实际 %d", len(metas))
	}
	if metas[0].ID != testFileID || metas[0].TenantID != testTenant {
		t.Fatalf("首条记录字段不匹配: %+v", metas[0])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestListByTenantUsesCursorAndFileNameFilter(t *testing.T) {
	store, mock := newMockStore(t)
	after := time.Date(2026, 11, 27, 14, 0, 0, 0, time.UTC)
	mock.ExpectQuery(normalizedListAfterQuery()).
		WithArgs(testTenant, "", "设计", after, testFileID, 3).
		WillReturnRows(metaRows())

	metas, err := store.ListByTenant(context.Background(), testTenant, ListOptions{
		Limit:    2,
		FileName: " 设计 ",
		After:    after,
		AfterID:  testFileID,
	})
	if err != nil {
		t.Fatalf("按游标查询列表失败: %v", err)
	}
	if metas == nil || len(metas) != 0 {
		t.Fatalf("空结果应返回非 nil 空切片，实际 %#v", metas)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestListByTenantReturnsEmptySlice(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedListQuery()).WithArgs(testTenant, "", "", MaxListLimit+1).
		WillReturnRows(metaRows())

	metas, err := store.ListByTenant(context.Background(), testTenant,
		ListOptions{Limit: MaxListLimit})
	if err != nil {
		t.Fatalf("查询空列表失败: %v", err)
	}
	if metas == nil || len(metas) != 0 {
		t.Fatalf("空结果应返回非 nil 空切片，实际 %#v", metas)
	}
}

func TestListByTenantRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	cases := map[string]struct {
		tenant string
		opts   ListOptions
	}{
		"非法租户":         {tenant: "not-a-uuid", opts: ListOptions{Limit: 10}},
		"零条数":          {tenant: testTenant, opts: ListOptions{Limit: 0}},
		"超过上限":         {tenant: testTenant, opts: ListOptions{Limit: MaxListLimit + 1}},
		"非法过滤编码":       {tenant: testTenant, opts: ListOptions{Limit: 10, FileName: string([]byte{0xff})}},
		"过滤超长":         {tenant: testTenant, opts: ListOptions{Limit: 10, FileName: strings.Repeat("中", 100)}},
		"游标缺少文件标识":     {tenant: testTenant, opts: ListOptions{Limit: 10, After: time.Now()}},
		"游标文件标识非 UUID": {tenant: testTenant, opts: ListOptions{Limit: 10, After: time.Now(), AfterID: "bad"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := store.ListByTenant(context.Background(), tc.tenant,
				tc.opts); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("应返回 ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestListByTenantQueryError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedListQuery()).WithArgs(testTenant, "", 11).
		WillReturnError(errors.New("connection reset"))

	if _, err := store.ListByTenant(context.Background(), testTenant,
		ListOptions{Limit: 10}); err == nil {
		t.Fatal("数据库错误应向上返回")
	}
}

func TestListQueryEnforcesTenantFilter(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "COALESCE(NULLIF($2::text, ''), 'active')",
		"POSITION(lower($3::text) IN lower(file_name)) > 0",
		"ORDER BY created_at DESC", "LIMIT $4"} {
		if !strings.Contains(listQuery, want) {
			t.Fatalf("列表查询必须包含 %q: %s", want, listQuery)
		}
	}
	for _, want := range []string{"(created_at, id) < ($4::timestamptz, $5::uuid)", "LIMIT $6"} {
		if !strings.Contains(listAfterQuery, want) {
			t.Fatalf("游标列表查询必须包含 %q: %s", want, listAfterQuery)
		}
	}
}

func TestMarkDeletedUpdatesActiveFile(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedMarkDeletedQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.MarkDeleted(context.Background(), testTenant, testFileID); err != nil {
		t.Fatalf("逻辑删除失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestMarkDeletedMissingFileReturnsNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedMarkDeletedQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := store.MarkDeleted(context.Background(), testTenant, testFileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("影响行数为 0 应返回 ErrNotFound, got %v", err)
	}
}

func TestMarkDeletedRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if err := store.MarkDeleted(context.Background(), "not-a-uuid", testFileID); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法租户应返回 ErrInvalidArgument, got %v", err)
	}
	if err := store.MarkDeleted(context.Background(), testTenant, "not-a-uuid"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法文件标识应返回 ErrInvalidArgument, got %v", err)
	}
}

func TestMarkDeletedPropagatesDatabaseError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedMarkDeletedQuery()).WithArgs(testTenant, testFileID).
		WillReturnError(errors.New("connection reset"))

	err := store.MarkDeleted(context.Background(), testTenant, testFileID)
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("数据库错误应原样上抛，实际 %v", err)
	}
}

func TestMarkDeletedQueryEnforcesTenantFilter(t *testing.T) {
	for _, want := range []string{"SET status = 'deleted'", "tenant_id = $1::uuid",
		"id = $2::uuid", "status = 'active'"} {
		if !strings.Contains(markDeletedQuery, want) {
			t.Fatalf("删除查询必须包含 %q: %s", want, markDeletedQuery)
		}
	}
}

func TestRestoreActivatesDeletedFile(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedRestoreQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.Restore(context.Background(), testTenant, testFileID); err != nil {
		t.Fatalf("恢复文件失败: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL 期望未满足: %v", err)
	}
}

func TestRestoreMissingFileReturnsNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedRestoreQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := store.Restore(context.Background(), testTenant, testFileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("影响行数为 0 应返回 ErrNotFound, got %v", err)
	}
}

func TestRestoreRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if err := store.Restore(context.Background(), "not-a-uuid", testFileID); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法租户应返回 ErrInvalidArgument, got %v", err)
	}
	if err := store.Restore(context.Background(), testTenant, "not-a-uuid"); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法文件标识应返回 ErrInvalidArgument, got %v", err)
	}
}

func TestRestorePropagatesDatabaseError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedRestoreQuery()).WithArgs(testTenant, testFileID).
		WillReturnError(errors.New("connection reset"))

	err := store.Restore(context.Background(), testTenant, testFileID)
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("数据库错误应原样上抛，实际 %v", err)
	}
}

func TestRestoreQueryEnforcesTenantAndDeletedFilter(t *testing.T) {
	for _, want := range []string{"SET status = 'active'", "deleted_at = NULL",
		"tenant_id = $1::uuid", "id = $2::uuid", "status = 'deleted'"} {
		if !strings.Contains(restoreQuery, want) {
			t.Fatalf("恢复查询必须包含 %q: %s", want, restoreQuery)
		}
	}
}

func TestGetByTenantAndIDQueryError(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedQuery()).WithArgs(testTenant, testFileID).
		WillReturnError(errors.New("connection reset"))

	if _, err := store.GetByTenantAndID(context.Background(), testTenant, testFileID); err == nil {
		t.Fatal("数据库错误应向上返回")
	}
}

func normalizedPurgeCandidatesQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(listPurgeCandidatesQuery), " "))
}

func normalizedDeletePurgedQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(deletePurgedQuery), " "))
}

func TestMarkDeletedRecordsDeletedAt(t *testing.T) {
	if !strings.Contains(markDeletedQuery, "deleted_at = now()") {
		t.Fatalf("逻辑删除必须记录删除时间: %s", markDeletedQuery)
	}
}

func TestListPurgeCandidatesReturnsFiles(t *testing.T) {
	store, mock := newMockStore(t)
	cutoff := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	rows := sqlmock.NewRows([]string{"id", "tenant_id", "object_key"}).
		AddRow(testFileID, testTenant, testObjectKey)
	mock.ExpectQuery(normalizedPurgeCandidatesQuery()).WithArgs(cutoff, 10).
		WillReturnRows(rows)

	files, err := store.ListPurgeCandidates(context.Background(), cutoff, 10)
	if err != nil {
		t.Fatalf("查询待清理文件失败: %v", err)
	}
	if len(files) != 1 || files[0].ID != testFileID || files[0].TenantID != testTenant ||
		files[0].ObjectKey != testObjectKey {
		t.Fatalf("待清理文件解析异常: %+v", files)
	}
}

func TestListPurgeCandidatesRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.ListPurgeCandidates(context.Background(), time.Time{}, 10); err == nil {
		t.Fatal("空截止时间应被拒绝")
	}
	if _, err := store.ListPurgeCandidates(context.Background(), time.Now(), 0); err == nil {
		t.Fatal("非正单批条数应被拒绝")
	}
	if _, err := store.ListPurgeCandidates(context.Background(), time.Now(), MaxPurgeBatch+1); err == nil {
		t.Fatal("超过单批硬上限应被拒绝")
	}
}

func TestListPurgeCandidatesQueryMatchesDeletedBeforeCutoff(t *testing.T) {
	for _, want := range []string{"status = 'deleted'", "deleted_at IS NOT NULL",
		"deleted_at < $1", "ORDER BY deleted_at ASC"} {
		if !strings.Contains(listPurgeCandidatesQuery, want) {
			t.Fatalf("待清理查询必须包含 %q: %s", want, listPurgeCandidatesQuery)
		}
	}
}

func TestDeletePurgedRemovesRow(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedDeletePurgedQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 1))

	if err := store.DeletePurged(context.Background(), testTenant, testFileID); err != nil {
		t.Fatalf("物理删除应成功: %v", err)
	}
}

func TestDeletePurgedMissingRowReturnsNotFound(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectExec(normalizedDeletePurgedQuery()).WithArgs(testTenant, testFileID).
		WillReturnResult(sqlmock.NewResult(0, 0))

	if err := store.DeletePurged(context.Background(), testTenant, testFileID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("影响行数为 0 应返回 ErrNotFound，实际 %v", err)
	}
}

func TestDeletePurgedRejectsInvalidArguments(t *testing.T) {
	store, _ := newMockStore(t)
	if err := store.DeletePurged(context.Background(), "bad", testFileID); err == nil {
		t.Fatal("非法租户标识应被拒绝")
	}
	if err := store.DeletePurged(context.Background(), testTenant, "bad"); err == nil {
		t.Fatal("非法文件标识应被拒绝")
	}
}

func TestDeletePurgedEnforcesTenantAndStatusFilter(t *testing.T) {
	for _, want := range []string{"tenant_id = $1::uuid", "id = $2::uuid", "status = 'deleted'"} {
		if !strings.Contains(deletePurgedQuery, want) {
			t.Fatalf("物理删除查询必须包含 %q: %s", want, deletePurgedQuery)
		}
	}
}

func normalizedListObjectKeysQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(listObjectKeysQuery), " "))
}

func normalizedExistsObjectKeyQuery() string {
	return regexp.QuoteMeta(strings.Join(strings.Fields(existsObjectKeyQuery), " "))
}

func TestListObjectKeysPagesByKey(t *testing.T) {
	store, mock := newMockStore(t)
	rows := sqlmock.NewRows([]string{"object_key"}).
		AddRow("tenant/202611/a").
		AddRow("tenant/202611/b")
	mock.ExpectQuery(normalizedListObjectKeysQuery()).WithArgs("", 10).WillReturnRows(rows)

	keys, err := store.ListObjectKeys(context.Background(), "", 10)
	if err != nil {
		t.Fatalf("枚举对象键失败: %v", err)
	}
	if len(keys) != 2 || keys[1] != "tenant/202611/b" {
		t.Fatalf("对象键解析异常: %v", keys)
	}
}

func TestListObjectKeysRejectsInvalidLimit(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.ListObjectKeys(context.Background(), "", 0); err == nil {
		t.Fatal("非正单批条数应被拒绝")
	}
	if _, err := store.ListObjectKeys(context.Background(), "", MaxObjectKeyBatch+1); err == nil {
		t.Fatal("超过单批硬上限应被拒绝")
	}
}

func TestListObjectKeysQueryIsKeysetPaginated(t *testing.T) {
	for _, want := range []string{"object_key > $1", "ORDER BY object_key", "LIMIT $2"} {
		if !strings.Contains(listObjectKeysQuery, want) {
			t.Fatalf("对象键查询必须包含 %q: %s", want, listObjectKeysQuery)
		}
	}
}

func TestExistsObjectKey(t *testing.T) {
	store, mock := newMockStore(t)
	mock.ExpectQuery(normalizedExistsObjectKeyQuery()).WithArgs(testObjectKey).
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))

	exists, err := store.ExistsObjectKey(context.Background(), testObjectKey)
	if err != nil || !exists {
		t.Fatalf("对象键应存在，实际 (%v, %v)", exists, err)
	}

	mock.ExpectQuery(normalizedExistsObjectKeyQuery()).WithArgs(testObjectKey).
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}))
	exists, err = store.ExistsObjectKey(context.Background(), testObjectKey)
	if err != nil || exists {
		t.Fatalf("对象键不存在时应返回 false，实际 (%v, %v)", exists, err)
	}
}

func TestExistsObjectKeyRejectsEmptyKey(t *testing.T) {
	store, _ := newMockStore(t)
	if _, err := store.ExistsObjectKey(context.Background(), "  "); err == nil {
		t.Fatal("空对象键应被拒绝")
	}
}
