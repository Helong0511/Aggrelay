package notify_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"aggrelay/internal/notify"
)

func openNotifyIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("AGGRELAY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 AGGRELAY_TEST_DATABASE_URL，跳过真实 PostgreSQL 集成测试")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	db.SetMaxOpenConns(10)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM notifications").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("notifications 表不可用，请先执行 deploy/migrations/0012: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func notifyContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func cleanupNotifyTenant(t *testing.T, db *sql.DB, tenantID string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(),
		"DELETE FROM notifications WHERE tenant_id = $1::uuid", tenantID); err != nil {
		t.Fatalf("清理通知失败: %v", err)
	}
}

func mkNotification(tenantID, userID, sourceEventID, title string, createdAt time.Time) *notify.Notification {
	n := &notify.Notification{
		TenantID:      tenantID,
		UserID:        userID,
		Category:      notify.CategoryTask,
		Type:          "task.created",
		Title:         title,
		Body:          "正文",
		SourceEventID: sourceEventID,
		CreatedAt:     createdAt,
	}
	_ = notify.New(n)
	return n
}

// TestIntegrationNotificationStore 验证真实 PostgreSQL 上通知的幂等写入、
// 键集分页、状态过滤、标记已读幂等、未读统计与过期清理。
func TestIntegrationNotificationStore(t *testing.T) {
	db := openNotifyIntegrationDB(t)
	ctx := notifyContext(t)
	store := notify.NewPostgresStore(db)

	tenantID := uuid.NewString()
	otherTenant := uuid.NewString()
	userA := uuid.NewString()
	userB := uuid.NewString()
	t.Cleanup(func() {
		cleanupNotifyTenant(t, db, tenantID)
		cleanupNotifyTenant(t, db, otherTenant)
	})

	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first := mkNotification(tenantID, userA, "task-1:1", "第一条", base)
	inserted, err := store.CreateIfNew(ctx, first)
	if err != nil || !inserted {
		t.Fatalf("首次写入应成功: inserted=%v err=%v", inserted, err)
	}
	dup := mkNotification(tenantID, userA, "task-1:1", "重复", base.Add(time.Second))
	inserted, err = store.CreateIfNew(ctx, dup)
	if err != nil || inserted {
		t.Fatalf("重复写入应被去重: inserted=%v err=%v", inserted, err)
	}

	second := mkNotification(tenantID, userA, "task-2:1", "第二条", base.Add(2*time.Second))
	third := mkNotification(tenantID, userB, "task-2:1", "给B的第二条", base.Add(3*time.Second))
	other := mkNotification(otherTenant, userA, "task-x:1", "跨租户", base.Add(4*time.Second))
	for _, n := range []*notify.Notification{second, third, other} {
		if _, err := store.CreateIfNew(ctx, n); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}

	page1, err := store.ListByUser(ctx, tenantID, userA, notify.ListOptions{Limit: 1})
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	if len(page1) != 2 {
		t.Fatalf("limit+1 应返回 2 条, got %d", len(page1))
	}
	if page1[0].ID != second.ID || page1[1].ID != first.ID {
		t.Fatalf("应按 created_at DESC 排序: %+v", page1)
	}

	page2, err := store.ListByUser(ctx, tenantID, userA, notify.ListOptions{
		Limit: 10, AfterCreatedAt: page1[0].CreatedAt, AfterID: page1[0].ID,
	})
	if err != nil || len(page2) != 1 || page2[0].ID != first.ID {
		t.Fatalf("游标翻页不符: %+v err=%v", page2, err)
	}

	onlyRead, err := store.ListByUser(ctx, tenantID, userA, notify.ListOptions{Limit: 10, Status: notify.StatusRead})
	if err != nil || len(onlyRead) != 0 {
		t.Fatalf("未读过滤应返回空: %+v err=%v", onlyRead, err)
	}
	cross, err := store.ListByUser(ctx, otherTenant, userA, notify.ListOptions{Limit: 10})
	if err != nil || len(cross) != 1 {
		t.Fatalf("跨租户应只看到本租户通知: %+v err=%v", cross, err)
	}

	count, err := store.UnreadCount(ctx, tenantID, userA)
	if err != nil || count != 2 {
		t.Fatalf("A 的未读数应为 2, got %d err=%v", count, err)
	}

	if err := store.MarkRead(ctx, tenantID, userA, first.ID); err != nil {
		t.Fatalf("标记已读失败: %v", err)
	}
	if err := store.MarkRead(ctx, tenantID, userA, first.ID); err != nil {
		t.Fatalf("重复标记已读应幂等成功: %v", err)
	}
	count, _ = store.UnreadCount(ctx, tenantID, userA)
	if count != 1 {
		t.Fatalf("标记后未读数应为 1, got %d", count)
	}
	if err := store.MarkRead(ctx, tenantID, userA, uuid.NewString()); !errors.Is(err, notify.ErrNotFound) {
		t.Fatalf("不存在应返回 ErrNotFound, got %v", err)
	}
	if err := store.MarkRead(ctx, tenantID, userB, first.ID); !errors.Is(err, notify.ErrNotFound) {
		t.Fatalf("跨用户标记应返回 ErrNotFound, got %v", err)
	}

	// 过期清理：把 first 的 created_at 回写到很久之前，再 PurgeBefore。
	old := base.Add(-48 * time.Hour)
	if _, err := db.ExecContext(ctx,
		"UPDATE notifications SET created_at = $1 WHERE tenant_id = $2::uuid AND id = $3::uuid",
		old, tenantID, first.ID); err != nil {
		t.Fatalf("回写时间失败: %v", err)
	}
	deleted, err := store.PurgeBefore(ctx, base.Add(-24*time.Hour), 100)
	if err != nil || deleted != 1 {
		t.Fatalf("应清理 1 条过期通知, deleted=%d err=%v", deleted, err)
	}
}
