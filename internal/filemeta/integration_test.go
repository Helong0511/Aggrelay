package filemeta

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// openIntegrationDB 连接真实 PostgreSQL 用于集成验证。
// 未设置 AGGRELAY_TEST_DATABASE_URL 时跳过，保证默认 go test 不依赖外部服务。
func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("AGGRELAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 AGGRELAY_TEST_DATABASE_URL，跳过真实 PostgreSQL 集成测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	db.SetMaxOpenConns(5)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM files").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("files 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// integrationContext 为单个集成用例提供带超时的上下文。
func integrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func integrationDigest(ch byte) string { return strings.Repeat(string(ch), 64) }

// TestIntegrationFileMetaLifecycle 在真实 PostgreSQL 上验证文件元数据
// 插入、租户隔离、唯一冲突、游标分页、文件名过滤、逻辑删除与恢复。
func TestIntegrationFileMetaLifecycle(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := NewPostgresStore(db)

	tenantA := uuid.NewString()
	tenantB := uuid.NewString()
	user := uuid.NewString()
	t.Cleanup(func() {
		for _, tid := range []string{tenantA, tenantB} {
			_, _ = db.ExecContext(context.Background(), "DELETE FROM files WHERE tenant_id = $1::uuid", tid)
		}
	})

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	files := []*FileMeta{
		{ID: uuid.NewString(), TenantID: tenantA, UploaderUserID: user,
			FileName: "annual-report.pdf", ObjectKey: tenantA + "/202611/" + uuid.NewString(),
			SHA256: integrationDigest('a'), SizeBytes: 10, ContentType: "application/pdf",
			Status: StatusActive},
		{ID: uuid.NewString(), TenantID: tenantA, UploaderUserID: user,
			FileName: "notes.txt", ObjectKey: tenantA + "/202611/" + uuid.NewString(),
			SHA256: integrationDigest('b'), SizeBytes: 20, ContentType: "text/plain",
			Status: StatusActive},
		{ID: uuid.NewString(), TenantID: tenantA, UploaderUserID: user,
			FileName: "REPORT-final.pdf", ObjectKey: tenantA + "/202611/" + uuid.NewString(),
			SHA256: integrationDigest('c'), SizeBytes: 30, ContentType: "application/pdf",
			Status: StatusActive},
	}
	for i, m := range files {
		if err := store.Insert(ctx, m); err != nil {
			t.Fatalf("插入第 %d 条元数据失败: %v", i, err)
		}
		// created_at 由存储层默认填充，这里回写固定时间以保证排序断言稳定。
		created := base.Add(time.Duration(i) * 30 * time.Second)
		if _, err := db.ExecContext(ctx,
			"UPDATE files SET created_at = $1 WHERE id = $2::uuid", created, m.ID); err != nil {
			t.Fatalf("回写创建时间失败: %v", err)
		}
		// Insert 不返回 created_at，这里同步内存值供游标断言使用。
		m.CreatedAt = created
	}
	oldest, middle, newest := files[0], files[1], files[2]

	if _, err := store.GetByTenantAndID(ctx, tenantB, oldest.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户查询应返回 ErrNotFound，实际 %v", err)
	}
	got, err := store.GetByTenantAndID(ctx, tenantA, oldest.ID)
	if err != nil {
		t.Fatalf("同租户查询失败: %v", err)
	}
	if got.FileName != oldest.FileName || got.Status != StatusActive {
		t.Fatalf("查询结果不匹配: %+v", got)
	}

	dup := *newest
	dup.ID = uuid.NewString()
	if err := store.Insert(ctx, &dup); !errors.Is(err, ErrConflict) {
		t.Fatalf("对象键重复插入应返回 ErrConflict，实际 %v", err)
	}

	listed, err := store.ListByTenant(ctx, tenantA, ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	// 存储层多取一条用于判定 hasMore，3 条数据 limit=2 应返回 3 条。
	if len(listed) != 3 {
		t.Fatalf("列表应返回 limit+1=3 条，实际 %d", len(listed))
	}
	if listed[0].ID != newest.ID || listed[1].ID != middle.ID || listed[2].ID != oldest.ID {
		t.Fatalf("列表排序应为创建时间倒序，实际 %s,%s,%s", listed[0].ID, listed[1].ID, listed[2].ID)
	}

	next, err := store.ListByTenant(ctx, tenantA, ListOptions{
		Limit: 2, After: middle.CreatedAt, AfterID: middle.ID,
	})
	if err != nil {
		t.Fatalf("游标查询失败: %v", err)
	}
	if len(next) != 1 || next[0].ID != oldest.ID {
		t.Fatalf("游标应只返回 oldest，实际 %+v", next)
	}

	filtered, err := store.ListByTenant(ctx, tenantA, ListOptions{Limit: 10, FileName: "report"})
	if err != nil {
		t.Fatalf("文件名过滤失败: %v", err)
	}
	if len(filtered) != 2 || filtered[0].ID != newest.ID || filtered[1].ID != oldest.ID {
		t.Fatalf("大小写不敏感子串过滤结果不符，实际 %+v", filtered)
	}

	byHash, err := store.GetByTenantUploaderAndHash(ctx, tenantA, user, strings.ToUpper(middle.SHA256))
	if err != nil {
		t.Fatalf("按摘要查询失败: %v", err)
	}
	if byHash.ID != middle.ID {
		t.Fatalf("按摘要应命中 middle，实际 %s", byHash.ID)
	}
	if _, err := store.GetByTenantUploaderAndHash(ctx, tenantB, user, middle.SHA256); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户摘要查询应返回 ErrNotFound，实际 %v", err)
	}

	if err := store.MarkDeleted(ctx, tenantA, oldest.ID); err != nil {
		t.Fatalf("逻辑删除失败: %v", err)
	}
	deleted, err := store.GetByTenantAndID(ctx, tenantA, oldest.ID)
	if err != nil || deleted.Status != StatusDeleted {
		t.Fatalf("删除后应仍可查到且状态为 deleted，实际 %+v err=%v", deleted, err)
	}
	active, err := store.ListByTenant(ctx, tenantA, ListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("删除后列表查询失败: %v", err)
	}
	for _, m := range active {
		if m.ID == oldest.ID {
			t.Fatal("逻辑删除的文件不应出现在列表中")
		}
	}
	if _, err := store.GetByTenantUploaderAndHash(ctx, tenantA, user, oldest.SHA256); !errors.Is(err, ErrNotFound) {
		t.Fatalf("逻辑删除的文件不应参与秒传，实际 %v", err)
	}
	if err := store.MarkDeleted(ctx, tenantB, oldest.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户删除应返回 ErrNotFound，实际 %v", err)
	}

	if err := store.Restore(ctx, tenantA, oldest.ID); err != nil {
		t.Fatalf("恢复文件失败: %v", err)
	}
	restored, err := store.GetByTenantAndID(ctx, tenantA, oldest.ID)
	if err != nil || restored.Status != StatusActive {
		t.Fatalf("恢复后状态应为 active，实际 %+v err=%v", restored, err)
	}
	if err := store.Restore(ctx, tenantA, oldest.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复恢复应返回 ErrNotFound，实际 %v", err)
	}
}
