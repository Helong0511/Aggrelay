package task

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// openTaskIntegrationDB 连接真实 PostgreSQL 用于任务模块集成验证。
// 未设置 AGGRELAY_TEST_DATABASE_URL 时跳过，保证默认 go test 不依赖外部服务。
func openTaskIntegrationDB(t *testing.T) *sql.DB {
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
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tasks").Scan(&n); err != nil {
		_ = db.Close()
		t.Fatalf("tasks 表不可用，请先执行 deploy/migrations: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func taskIntegrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func newIntegrationTask(tenantID, creatorID, assigneeID, title string) *Task {
	return &Task{
		ID:             uuid.NewString(),
		TenantID:       tenantID,
		Title:          title,
		Description:    "集成验证任务",
		AssigneeUserID: assigneeID,
		CreatorUserID:  creatorID,
		Status:         StatusPending,
	}
}

// TestIntegrationTaskLifecycle 在真实 PostgreSQL 上验证租户隔离、状态机、
// 回执提交、验收/驳回/取消、键集分页与行锁并发互斥。
func TestIntegrationTaskLifecycle(t *testing.T) {
	db := openTaskIntegrationDB(t)
	ctx := taskIntegrationContext(t)
	store := NewPostgresStore(db)

	tenantA := uuid.NewString()
	tenantB := uuid.NewString()
	creator := uuid.NewString()
	assignee := uuid.NewString()
	outsider := uuid.NewString()
	t.Cleanup(func() {
		for _, tenantID := range []string{tenantA, tenantB} {
			_, _ = db.ExecContext(context.Background(),
				"DELETE FROM task_receipts WHERE tenant_id = $1::uuid", tenantID)
			_, _ = db.ExecContext(context.Background(),
				"DELETE FROM tasks WHERE tenant_id = $1::uuid", tenantID)
		}
	})

	due := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond)
	first := newIntegrationTask(tenantA, creator, assignee, "月度巡检")
	first.DueAt = &due
	if err := store.Create(ctx, first); err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	if first.Version != 1 || first.Status != StatusPending || first.CreatedAt.IsZero() {
		t.Fatalf("创建后任务字段不符合预期: %+v", first)
	}
	if first.DueAt == nil || !first.DueAt.Equal(due) {
		t.Fatalf("截止时间未持久化: %+v", first.DueAt)
	}

	if _, err := store.GetByTenantAndID(ctx, tenantB, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户查询应返回 ErrNotFound，实际 %v", err)
	}
	if _, err := store.Accept(ctx, tenantB, first.ID, creator); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨租户验收应返回 ErrNotFound，实际 %v", err)
	}

	if _, _, err := store.SubmitReceipt(ctx, tenantA, first.ID, outsider, "越权回执"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非负责人提交应返回 ErrForbidden，实际 %v", err)
	}
	if _, err := store.Accept(ctx, tenantA, first.ID, assignee); !errors.Is(err, ErrForbidden) {
		t.Fatalf("非创建人验收应返回 ErrForbidden，实际 %v", err)
	}

	submitted, receipt, err := store.SubmitReceipt(ctx, tenantA, first.ID, assignee, "巡检完成，详见报告")
	if err != nil {
		t.Fatalf("提交回执失败: %v", err)
	}
	if submitted.Status != StatusSubmitted || submitted.Version != 2 || receipt.TaskID != first.ID {
		t.Fatalf("提交后状态不符合预期: task=%+v receipt=%+v", submitted, receipt)
	}
	if _, _, err := store.SubmitReceipt(ctx, tenantA, first.ID, assignee, "重复提交"); !errors.Is(err, ErrConflict) {
		t.Fatalf("submitted 重复提交应返回 ErrConflict，实际 %v", err)
	}
	receipts, err := store.ListReceipts(ctx, tenantA, first.ID)
	if err != nil || len(receipts) != 1 || receipts[0].Content != "巡检完成，详见报告" {
		t.Fatalf("回执列表不符合预期: %+v err=%v", receipts, err)
	}
	if other, err := store.ListReceipts(ctx, tenantB, first.ID); err != nil || len(other) != 0 {
		t.Fatalf("跨租户回执列表应为空，实际 %+v err=%v", other, err)
	}

	accepted, err := store.Accept(ctx, tenantA, first.ID, creator)
	if err != nil {
		t.Fatalf("验收失败: %v", err)
	}
	if accepted.Status != StatusAccepted || accepted.Version != 3 {
		t.Fatalf("验收后状态不符合预期: %+v", accepted)
	}
	if _, err := store.Accept(ctx, tenantA, first.ID, creator); !errors.Is(err, ErrConflict) {
		t.Fatalf("重复验收应返回 ErrConflict，实际 %v", err)
	}
	if _, _, err := store.SubmitReceipt(ctx, tenantA, first.ID, assignee, "终态提交"); !errors.Is(err, ErrConflict) {
		t.Fatalf("accepted 后再提交应返回 ErrConflict，实际 %v", err)
	}

	second := newIntegrationTask(tenantA, creator, assignee, "异常复核")
	if err := store.Create(ctx, second); err != nil {
		t.Fatalf("创建第二个任务失败: %v", err)
	}
	if _, _, err := store.SubmitReceipt(ctx, tenantA, second.ID, assignee, "首次回执"); err != nil {
		t.Fatalf("第二个任务提交失败: %v", err)
	}
	rejected, err := store.Reject(ctx, tenantA, second.ID, creator)
	if err != nil || rejected.Status != StatusRejected {
		t.Fatalf("驳回失败: %+v err=%v", rejected, err)
	}
	if _, _, err := store.SubmitReceipt(ctx, tenantA, second.ID, assignee, "补充材料"); err != nil {
		t.Fatalf("驳回后重新提交失败: %v", err)
	}
	canceled, err := store.Cancel(ctx, tenantA, second.ID, creator)
	if err != nil || canceled.Status != StatusCanceled {
		t.Fatalf("取消失败: %+v err=%v", canceled, err)
	}
	if _, err := store.Cancel(ctx, tenantA, second.ID, creator); !errors.Is(err, ErrConflict) {
		t.Fatalf("重复取消应返回 ErrConflict，实际 %v", err)
	}

	third := newIntegrationTask(tenantA, creator, assignee, "待取消任务")
	if err := store.Create(ctx, third); err != nil {
		t.Fatalf("创建第三个任务失败: %v", err)
	}
	if canceled, err := store.Cancel(ctx, tenantA, third.ID, creator); err != nil || canceled.Status != StatusCanceled {
		t.Fatalf("pending 取消失败: %+v err=%v", canceled, err)
	}
	if _, _, err := store.SubmitReceipt(ctx, tenantA, third.ID, assignee, "取消后提交"); !errors.Is(err, ErrConflict) {
		t.Fatalf("canceled 后提交应返回 ErrConflict，实际 %v", err)
	}

	// 固定创建时间，保证键集分页排序断言稳定。
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	for i, item := range []*Task{first, second, third} {
		created := base.Add(time.Duration(i) * 30 * time.Second)
		if _, err := db.ExecContext(ctx,
			"UPDATE tasks SET created_at = $1 WHERE tenant_id = $2::uuid AND id = $3::uuid",
			created, tenantA, item.ID); err != nil {
			t.Fatalf("回写创建时间失败: %v", err)
		}
		item.CreatedAt = created
	}

	listed, err := store.ListByTenant(ctx, tenantA, ListOptions{Limit: 2})
	if err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	if len(listed) != 3 || listed[0].ID != third.ID || listed[1].ID != second.ID || listed[2].ID != first.ID {
		t.Fatalf("列表排序或 limit+1 语义不符合预期: %+v", listed)
	}
	next, err := store.ListByTenant(ctx, tenantA, ListOptions{
		Limit: 2, After: second.CreatedAt, AfterID: second.ID,
	})
	if err != nil || len(next) != 1 || next[0].ID != first.ID {
		t.Fatalf("游标查询不符合预期: %+v err=%v", next, err)
	}
	onlyCanceled, err := store.ListByTenant(ctx, tenantA, ListOptions{Limit: 10, Status: StatusCanceled})
	if err != nil || len(onlyCanceled) != 2 {
		t.Fatalf("状态过滤不符合预期: %+v err=%v", onlyCanceled, err)
	}
	if foreign, err := store.ListByTenant(ctx, tenantB, ListOptions{Limit: 10}); err != nil || len(foreign) != 0 {
		t.Fatalf("跨租户列表应为空，实际 %+v err=%v", foreign, err)
	}
}

// TestIntegrationTaskConcurrentSubmit 验证同一任务并发提交回执时行锁互斥，
// 仅一个请求成功，其余按状态冲突拒绝，避免重复回执。
func TestIntegrationTaskConcurrentSubmit(t *testing.T) {
	db := openTaskIntegrationDB(t)
	ctx := taskIntegrationContext(t)
	store := NewPostgresStore(db)

	tenantID := uuid.NewString()
	creator := uuid.NewString()
	assignee := uuid.NewString()
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(),
			"DELETE FROM task_receipts WHERE tenant_id = $1::uuid", tenantID)
		_, _ = db.ExecContext(context.Background(),
			"DELETE FROM tasks WHERE tenant_id = $1::uuid", tenantID)
	})

	item := newIntegrationTask(tenantID, creator, assignee, "并发提交")
	if err := store.Create(ctx, item); err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}

	const workers = 2
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
		other   []error
	)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := store.SubmitReceipt(ctx, tenantID, item.ID, assignee, "并发回执")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				success++
				return
			}
			other = append(other, err)
		}()
	}
	close(start)
	wg.Wait()

	if success != 1 {
		t.Fatalf("并发提交应仅成功一次，实际 %d，其他错误: %v", success, other)
	}
	for _, err := range other {
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("失败请求应为 ErrConflict，实际 %v", err)
		}
	}
	receipts, err := store.ListReceipts(ctx, tenantID, item.ID)
	if err != nil || len(receipts) != 1 {
		t.Fatalf("并发提交后应只有一条回执，实际 %+v err=%v", receipts, err)
	}
}
