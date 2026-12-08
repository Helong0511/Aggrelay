package event_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"aggrelay/internal/event"
	"aggrelay/internal/task"
	"aggrelay/internal/webhook"
)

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
	db.SetMaxOpenConns(10)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	for _, table := range []string{"sys_event_outbox", "sys_event_inbox", "sys_webhook_inbox"} {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			_ = db.Close()
			t.Fatalf("%s 表不可用，请先执行 deploy/migrations: %v", table, err)
		}
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func integrationContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func cleanupTenant(t *testing.T, db *sql.DB, tenantID string) {
	t.Helper()
	ctx := context.Background()
	for _, table := range []string{"sys_event_outbox", "sys_event_inbox", "sys_webhook_inbox", "task_receipts", "tasks"} {
		if _, err := db.ExecContext(ctx, "DELETE FROM "+table+" WHERE tenant_id = $1::uuid", tenantID); err != nil {
			t.Fatalf("清理 %s 失败: %v", table, err)
		}
	}
}

func newOutboxEvent(tenantID, sourceSystem, kind string, aggregateID string) *event.Event {
	return &event.Event{
		TenantID:      tenantID,
		EventType:     "test.created",
		EventVersion:  1,
		SourceSystem:  sourceSystem,
		SourceEventID: kind,
		AggregateType: "test",
		AggregateID:   aggregateID,
		Payload:       json.RawMessage(`{"ok":true}`),
	}
}

// TestIntegrationOutboxLifecycle 验证真实 PostgreSQL 上的追加幂等、领取租约、
// 投递成功、失败退避、死信重试、Inbox 去重与过期清理。
func TestIntegrationOutboxLifecycle(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := event.NewPostgresStore(db)

	tenantID := uuid.NewString()
	sourceSystem := "test." + uuid.NewString()[:8]
	t.Cleanup(func() { cleanupTenant(t, db, tenantID) })

	first := newOutboxEvent(tenantID, sourceSystem, "agg-1", uuid.NewString())
	if err := store.Append(ctx, first); err != nil {
		t.Fatalf("追加事件失败: %v", err)
	}
	if first.Status != event.StatusPending || first.Attempts != 0 {
		t.Fatalf("新事件状态不符: %+v", first)
	}
	duplicate := newOutboxEvent(tenantID, sourceSystem, "agg-1", uuid.NewString())
	if err := store.Append(ctx, duplicate); !errors.Is(err, event.ErrConflict) {
		t.Fatalf("重复来源事件应返回 ErrConflict, got %v", err)
	}

	claimed := claimMine(t, ctx, store, first.ID)
	if claimed.Attempts != 1 || claimed.Status != event.StatusDelivering || claimed.LockedUntil == nil {
		t.Fatalf("领取结果不符: %+v", claimed)
	}
	if err := store.MarkDelivered(ctx, first.ID, *claimed.LockedUntil); err != nil {
		t.Fatalf("标记投递成功失败: %v", err)
	}
	delivered, err := store.GetByTenantAndID(ctx, tenantID, first.ID)
	if err != nil || delivered.Status != event.StatusDelivered || delivered.DeliveredAt == nil {
		t.Fatalf("投递后状态不符: %+v err=%v", delivered, err)
	}
	if err := store.MarkDelivered(ctx, first.ID, *claimed.LockedUntil); !errors.Is(err, event.ErrConflict) {
		t.Fatalf("重复标记应返回 ErrConflict, got %v", err)
	}

	retryable := newOutboxEvent(tenantID, sourceSystem, "agg-2", uuid.NewString())
	if err := store.Append(ctx, retryable); err != nil {
		t.Fatalf("追加可重试事件失败: %v", err)
	}
	retryClaim := claimMine(t, ctx, store, retryable.ID)
	if err := store.MarkFailed(ctx, retryable.ID, "temporary", time.Now().UTC(), *retryClaim.LockedUntil, false); err != nil {
		t.Fatalf("标记失败事件失败: %v", err)
	}
	failed, _ := store.GetByTenantAndID(ctx, tenantID, retryable.ID)
	if failed.Status != event.StatusFailed {
		t.Fatalf("失败事件状态不符: %+v", failed)
	}
	retried, err := store.RetryDead(ctx, tenantID, retryable.ID)
	if err != nil || retried.Status != event.StatusPending || retried.Attempts != 0 {
		t.Fatalf("重置失败事件不符: %+v err=%v", retried, err)
	}

	dead := newOutboxEvent(tenantID, sourceSystem, "agg-3", uuid.NewString())
	if err := store.Append(ctx, dead); err != nil {
		t.Fatalf("追加死信事件失败: %v", err)
	}
	deadClaim := claimMine(t, ctx, store, dead.ID)
	if err := store.MarkFailed(ctx, dead.ID, "permanent", time.Now().UTC(), *deadClaim.LockedUntil, true); err != nil {
		t.Fatalf("标记死信失败: %v", err)
	}
	if _, err := store.RetryDead(ctx, tenantID, dead.ID); err != nil {
		t.Fatalf("死信重试失败: %v", err)
	}

	inbox := &event.InboxEvent{
		TenantID:     tenantID,
		ConsumerName: "aggrelay.core",
		EventID:      first.ID,
		SourceSystem: sourceSystem,
		EventType:    "test.created",
		EventVersion: 1,
	}
	inserted, err := store.InsertInbox(ctx, inbox)
	if err != nil || !inserted {
		t.Fatalf("首次入站应成功: inserted=%v err=%v", inserted, err)
	}
	inserted, err = store.InsertInbox(ctx, inbox)
	if err != nil || inserted {
		t.Fatalf("重复入站应被去重: inserted=%v err=%v", inserted, err)
	}

	if _, err := store.PurgeBefore(ctx, time.Now().UTC().Add(time.Hour), 100); err != nil {
		t.Fatalf("清理终态事件失败: %v", err)
	}
	if _, err := store.GetByTenantAndID(ctx, tenantID, first.ID); !errors.Is(err, event.ErrNotFound) {
		t.Fatalf("已投递事件应被清理, got %v", err)
	}

	listed, err := store.ListByTenant(ctx, tenantID, event.ListOptions{Limit: 100})
	if err != nil {
		t.Fatalf("列出事件失败: %v", err)
	}
	if len(listed) == 0 {
		t.Fatal("清理后仍应保留非终态事件")
	}
}

func claimMine(t *testing.T, ctx context.Context, store *event.PostgresStore, id string) *event.Event {
	t.Helper()
	claimed, err := store.ClaimBatch(ctx, event.MaxListLimit, 30*time.Second)
	if err != nil {
		t.Fatalf("领取事件失败: %v", err)
	}
	for _, e := range claimed {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("未领取到事件 %s", id)
	return nil
}

// TestIntegrationClaimReclaimsExpiredLease 验证崩溃场景：被领取后停留在 delivering
// 且租约过期的事件可被重新领取，避免事件永久滞留。
func TestIntegrationClaimReclaimsExpiredLease(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	store := event.NewPostgresStore(db)

	tenantID := uuid.NewString()
	sourceSystem := "test." + uuid.NewString()[:8]
	t.Cleanup(func() { cleanupTenant(t, db, tenantID) })

	ev := newOutboxEvent(tenantID, sourceSystem, "agg-lease", uuid.NewString())
	if err := store.Append(ctx, ev); err != nil {
		t.Fatalf("追加事件失败: %v", err)
	}

	firstClaim := claimMineWithLease(t, ctx, store, ev.ID, 1*time.Second)
	if firstClaim.Attempts != 1 || firstClaim.Status != event.StatusDelivering {
		t.Fatalf("首次领取结果不符: %+v", firstClaim)
	}

	time.Sleep(1200 * time.Millisecond)

	reclaimed := claimMineWithLease(t, ctx, store, ev.ID, 30*time.Second)
	if reclaimed.Attempts != 2 || reclaimed.Status != event.StatusDelivering {
		t.Fatalf("租约过期后应被重新领取: %+v", reclaimed)
	}
	// 旧 Worker 持有过期租约 token，不得改写已被新 Worker 领取的事件。
	if err := store.MarkDelivered(ctx, ev.ID, *firstClaim.LockedUntil); !errors.Is(err, event.ErrConflict) {
		t.Fatalf("旧租约 fencing 必须失败, got %v", err)
	}
	if err := store.MarkDelivered(ctx, ev.ID, *reclaimed.LockedUntil); err != nil {
		t.Fatalf("新租约应能标记投递成功: %v", err)
	}
}

func claimMineWithLease(t *testing.T, ctx context.Context, store *event.PostgresStore, id string, lease time.Duration) *event.Event {
	t.Helper()
	claimed, err := store.ClaimBatch(ctx, event.MaxListLimit, lease)
	if err != nil {
		t.Fatalf("领取事件失败: %v", err)
	}
	for _, e := range claimed {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("未领取到事件 %s", id)
	return nil
}

// TestIntegrationWebhookInbox 验证签名回调的入站去重与同事务 Outbox 追加。
func TestIntegrationWebhookInbox(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	eventStore := event.NewPostgresStore(db)
	webhookStore := webhook.NewPostgresStore(db)

	tenantID := uuid.NewString()
	t.Cleanup(func() { cleanupTenant(t, db, tenantID) })

	externalID := "evt-" + uuid.NewString()
	outbox := &event.Event{
		TenantID:      tenantID,
		EventType:     "payment.succeeded",
		EventVersion:  1,
		SourceSystem:  "stripe",
		SourceEventID: externalID,
		AggregateType: "webhook",
		AggregateID:   externalID,
		Payload:       json.RawMessage(`{"id":"` + externalID + `"}`),
	}
	inbound := &webhook.Inbound{
		TenantID:        tenantID,
		Provider:        "stripe",
		ExternalEventID: externalID,
		EventType:       "payment.succeeded",
		EventVersion:    1,
		Nonce:           "nonce-12345678",
		Payload:         json.RawMessage(`{"id":"` + externalID + `"}`),
	}
	inserted, err := webhookStore.Record(ctx, inbound, outbox)
	if err != nil || !inserted {
		t.Fatalf("首次回调应成功: inserted=%v err=%v", inserted, err)
	}
	if _, err := eventStore.GetByTenantAndID(ctx, tenantID, outbox.ID); err != nil {
		t.Fatalf("回调应追加 Outbox 事件: %v", err)
	}

	duplicateOutbox := *outbox
	duplicateOutbox.ID = ""
	inserted, err = webhookStore.Record(ctx, inbound, &duplicateOutbox)
	if err != nil || inserted {
		t.Fatalf("重复回调应去重: inserted=%v err=%v", inserted, err)
	}

	var count int
	if err := db.QueryRowContext(ctx,
		"SELECT count(*) FROM sys_webhook_inbox WHERE tenant_id = $1::uuid", tenantID).Scan(&count); err != nil {
		t.Fatalf("统计回调入站失败: %v", err)
	}
	if count != 1 {
		t.Fatalf("重复回调不应新增记录, got %d", count)
	}
}

// TestIntegrationTaskOutbox 验证任务创建与状态迁移在业务事务内追加事件。
func TestIntegrationTaskOutbox(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	eventStore := event.NewPostgresStore(db)
	taskStore := task.NewPostgresStore(db).WithOutbox(event.AppendTx)

	tenantID := uuid.NewString()
	creator := uuid.NewString()
	assignee := uuid.NewString()
	t.Cleanup(func() { cleanupTenant(t, db, tenantID) })

	created := &task.Task{
		ID:             uuid.NewString(),
		TenantID:       tenantID,
		Title:          "事件集成任务",
		Description:    "验证 Outbox",
		AssigneeUserID: assignee,
		CreatorUserID:  creator,
		Status:         task.StatusPending,
	}
	if err := taskStore.Create(ctx, created); err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	assertTaskEvent(t, ctx, eventStore, tenantID, created.ID+":1", "task.created")

	if _, _, err := taskStore.SubmitReceipt(ctx, tenantID, created.ID, assignee, "已完成"); err != nil {
		t.Fatalf("提交回执失败: %v", err)
	}
	assertTaskEvent(t, ctx, eventStore, tenantID, created.ID+":2", "task.receipt.submitted")

	if _, err := taskStore.Accept(ctx, tenantID, created.ID, creator); err != nil {
		t.Fatalf("验收任务失败: %v", err)
	}
	assertTaskEvent(t, ctx, eventStore, tenantID, created.ID+":3", "task.accepted")
}

func assertTaskEvent(t *testing.T, ctx context.Context, store *event.PostgresStore,
	tenantID, sourceEventID, eventType string) {
	t.Helper()
	events, err := store.ListByTenant(ctx, tenantID, event.ListOptions{Limit: event.MaxListLimit})
	if err != nil {
		t.Fatalf("列出任务事件失败: %v", err)
	}
	for _, e := range events {
		if e.SourceEventID == sourceEventID {
			if e.EventType != eventType {
				t.Fatalf("事件类型不匹配: got %s want %s", e.EventType, eventType)
			}
			return
		}
	}
	t.Fatalf("未找到任务事件 %s", sourceEventID)
}
