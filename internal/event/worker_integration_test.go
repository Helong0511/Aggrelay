package event_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"aggrelay/internal/event"
	"aggrelay/internal/notify"
)

// runWorker 启动 Worker 协程并返回停止函数；停止函数会等待 Run 退出，
// 避免前一个测试的 Worker 未退出就领取后续测试的事件，造成测试间串扰。
func runWorker(t *testing.T, worker *event.Worker) context.CancelFunc {
	t.Helper()
	runCtx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); worker.Run(runCtx) }()
	t.Cleanup(func() { stop(); wg.Wait() })
	return stop
}

// failingConsumer 总是返回错误，用于驱动退避与死信路径。
type failingConsumer struct {
	handles string
	calls   int
}

func (c *failingConsumer) Name() string          { return "failing" }
func (c *failingConsumer) Handles(t string) bool { return t == c.handles }
func (c *failingConsumer) Process(_ context.Context, _ *event.Event) error {
	c.calls++
	return errors.New("模拟消费者故障")
}

func cleanupWorkerTenant(t *testing.T, tenantID string) {
	t.Helper()
	db := openIntegrationDB(t)
	for _, table := range []string{"notifications", "sys_event_outbox"} {
		if _, err := db.ExecContext(context.Background(),
			"DELETE FROM "+table+" WHERE tenant_id = $1::uuid", tenantID); err != nil {
			t.Fatalf("清理 %s 失败: %v", table, err)
		}
	}
}

func notificationCount(t *testing.T, tenantID, sourceEventID string) int {
	t.Helper()
	db := openIntegrationDB(t)
	var n int
	if err := db.QueryRowContext(context.Background(),
		"SELECT count(*) FROM notifications WHERE tenant_id = $1::uuid AND source_event_id = $2",
		tenantID, sourceEventID).Scan(&n); err != nil {
		t.Fatalf("统计通知失败: %v", err)
	}
	return n
}

// TestIntegrationWorkerDeliversTaskNotification 验证真实 PostgreSQL 上
// Worker 领取任务事件、分发给通知消费者并幂等落库两条通知（负责人+创建人）。
func TestIntegrationWorkerDeliversTaskNotification(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	eventStore := event.NewPostgresStore(db)
	notifyStore := notify.NewPostgresStore(db)

	tenantID := uuid.NewString()
	assignee := uuid.NewString()
	creator := uuid.NewString()
	taskID := uuid.NewString()
	sourceEventID := taskID + ":1"
	t.Cleanup(func() { cleanupWorkerTenant(t, tenantID) })

	consumer := notify.NewTaskNotificationConsumer(notifyStore)
	worker, err := event.NewWorker(eventStore, []event.Consumer{consumer},
		event.WithPollInterval(150*time.Millisecond),
		event.WithBatchSize(10),
		event.WithLease(10*time.Second),
	)
	if err != nil {
		t.Fatalf("构造 Worker 失败: %v", err)
	}
	runWorker(t, worker)

	payload, _ := json.Marshal(map[string]any{
		"task_id":          taskID,
		"status":           "pending",
		"version":          1,
		"title":            "集成测试任务",
		"assignee_user_id": assignee,
		"creator_user_id":  creator,
	})
	out := &event.Event{
		TenantID:      tenantID,
		EventType:     "task.created",
		EventVersion:  1,
		SourceSystem:  "aggrelay-api",
		SourceEventID: sourceEventID,
		AggregateType: "task",
		AggregateID:   taskID,
		Payload:       payload,
	}
	if err := eventStore.Append(ctx, out); err != nil {
		t.Fatalf("追加事件失败: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
	var delivered *event.Event
	for time.Now().Before(deadline) {
		if got := notificationCount(t, tenantID, sourceEventID); got == 2 {
			delivered, _ = eventStore.GetByTenantAndID(ctx, tenantID, out.ID)
			if delivered != nil && delivered.Status == event.StatusDelivered {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got := notificationCount(t, tenantID, sourceEventID); got != 2 {
		t.Fatalf("应生成 2 条通知, got %d", got)
	}
	if delivered == nil || delivered.Status != event.StatusDelivered {
		t.Fatalf("事件应标记已投递, got %+v", delivered)
	}

	// 消费者幂等：重复处理同一事件不应新增通知（依赖唯一约束去重）。
	if err := consumer.Process(context.Background(), delivered); err != nil {
		t.Fatalf("重复处理应无副作用, got %v", err)
	}
	if got := notificationCount(t, tenantID, sourceEventID); got != 2 {
		t.Fatalf("重复处理后通知数应仍为 2, got %d", got)
	}
}

// TestIntegrationWorkerDeadLetter 验证消费者持续失败时事件进入死信状态。
func TestIntegrationWorkerDeadLetter(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	eventStore := event.NewPostgresStore(db)

	tenantID := uuid.NewString()
	t.Cleanup(func() { cleanupWorkerTenant(t, tenantID) })

	consumer := &failingConsumer{handles: "worker.dead.test"}
	worker, err := event.NewWorker(eventStore, []event.Consumer{consumer},
		event.WithPollInterval(150*time.Millisecond),
		event.WithBatchSize(10),
		event.WithLease(10*time.Second),
		event.WithMaxAttempts(1),
	)
	if err != nil {
		t.Fatalf("构造 Worker 失败: %v", err)
	}
	runWorker(t, worker)

	out := &event.Event{
		TenantID:      tenantID,
		EventType:     "worker.dead.test",
		EventVersion:  1,
		SourceSystem:  "test",
		SourceEventID: "dead-" + uuid.NewString(),
		AggregateType: "test",
		AggregateID:   uuid.NewString(),
		Payload:       json.RawMessage(`{}`),
	}
	if err := eventStore.Append(ctx, out); err != nil {
		t.Fatalf("追加事件失败: %v", err)
	}

	deadline := time.Now().Add(8 * time.Second)
	var got *event.Event
	for time.Now().Before(deadline) {
		got, _ = eventStore.GetByTenantAndID(ctx, tenantID, out.ID)
		if got != nil && got.Status == event.StatusDead {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got == nil || got.Status != event.StatusDead {
		t.Fatalf("事件应进入死信, got %+v", got)
	}
}

// TestIntegrationConcurrentWorkersNoDuplicateNotifications 验证两个 Worker 实例共享同一
// PostgreSQL 时，FOR UPDATE SKIP LOCKED 领取与消费者唯一约束共同保证通知不重复。
func TestIntegrationConcurrentWorkersNoDuplicateNotifications(t *testing.T) {
	db := openIntegrationDB(t)
	ctx := integrationContext(t)
	eventStore := event.NewPostgresStore(db)
	notifyStore := notify.NewPostgresStore(db)

	tenantID := uuid.NewString()
	assignee := uuid.NewString()
	creator := uuid.NewString()
	t.Cleanup(func() { cleanupWorkerTenant(t, tenantID) })

	consumer := notify.NewTaskNotificationConsumer(notifyStore)
	for i := 0; i < 2; i++ {
		worker, err := event.NewWorker(eventStore, []event.Consumer{consumer},
			event.WithPollInterval(100*time.Millisecond),
			event.WithBatchSize(10),
			event.WithLease(10*time.Second),
		)
		if err != nil {
			t.Fatalf("构造 Worker %d 失败: %v", i, err)
		}
		runWorker(t, worker)
	}

	type taskCase struct {
		sourceEventID string
		eventID       string
	}
	const taskCount = 6
	cases := make([]taskCase, 0, taskCount)
	for i := 0; i < taskCount; i++ {
		taskID := uuid.NewString()
		sourceEventID := taskID + ":1"
		payload, _ := json.Marshal(map[string]any{
			"task_id":          taskID,
			"status":           "pending",
			"version":          1,
			"title":            "并发投递测试",
			"assignee_user_id": assignee,
			"creator_user_id":  creator,
		})
		out := &event.Event{
			TenantID:      tenantID,
			EventType:     "task.created",
			EventVersion:  1,
			SourceSystem:  "aggrelay-api",
			SourceEventID: sourceEventID,
			AggregateType: "task",
			AggregateID:   taskID,
			Payload:       payload,
		}
		if err := eventStore.Append(ctx, out); err != nil {
			t.Fatalf("追加事件 %d 失败: %v", i, err)
		}
		cases = append(cases, taskCase{sourceEventID: sourceEventID, eventID: out.ID})
	}

	deadline := time.Now().Add(15 * time.Second)
	for {
		done := true
		for _, tc := range cases {
			got, err := eventStore.GetByTenantAndID(ctx, tenantID, tc.eventID)
			if err != nil || got == nil || got.Status != event.StatusDelivered {
				done = false
				break
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待并发 Worker 投递超时")
		}
		time.Sleep(100 * time.Millisecond)
	}

	for i, tc := range cases {
		if got := notificationCount(t, tenantID, tc.sourceEventID); got != 2 {
			t.Fatalf("任务 %d 应恰好生成 2 条通知, got %d", i, got)
		}
	}
}
