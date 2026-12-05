package notify

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"aggrelay/internal/event"
)

type fakeNotifier struct {
	created []*Notification
	err     error
}

func (f *fakeNotifier) CreateIfNew(_ context.Context, n *Notification) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	f.created = append(f.created, n)
	return true, nil
}

func taskEvent(eventType string, payload map[string]any) *event.Event {
	p, _ := json.Marshal(payload)
	return &event.Event{
		ID:            "33333333-3333-3333-3333-333333333333",
		TenantID:      "11111111-1111-1111-1111-111111111111",
		EventType:     eventType,
		SourceEventID: "task-1:1",
		Payload:       p,
	}
}

func TestConsumerHandlesTaskEvents(t *testing.T) {
	c := NewTaskNotificationConsumer(&fakeNotifier{})
	for _, et := range []string{"task.created", "task.receipt.submitted", "task.accepted", "task.rejected", "task.canceled"} {
		if !c.Handles(et) {
			t.Fatalf("应处理 %s", et)
		}
	}
	if c.Handles("file.uploaded") {
		t.Fatal("不应处理非 task 事件")
	}
	if c.Name() != "task-notification" {
		t.Fatalf("消费者名错误: %s", c.Name())
	}
}

func TestConsumerCreatesForAssigneeAndCreator(t *testing.T) {
	store := &fakeNotifier{}
	c := NewTaskNotificationConsumer(store)
	e := taskEvent("task.created", map[string]any{
		"task_id":          "t-1",
		"status":           "pending",
		"title":            "季度检查",
		"assignee_user_id": "22222222-2222-2222-2222-222222222222",
		"creator_user_id":  "33333333-3333-3333-3333-333333333333",
	})
	if err := c.Process(context.Background(), e); err != nil {
		t.Fatalf("处理失败: %v", err)
	}
	if len(store.created) != 2 {
		t.Fatalf("应为负责人与创建人各生成一条, got %d", len(store.created))
	}
	for _, n := range store.created {
		if n.Category != CategoryTask || n.Type != "task.created" || n.SourceEventID != "task-1:1" {
			t.Fatalf("通知字段错误: %+v", n)
		}
		if n.UserID != "22222222-2222-2222-2222-222222222222" && n.UserID != "33333333-3333-3333-3333-333333333333" {
			t.Fatalf("接收人错误: %s", n.UserID)
		}
	}
}

func TestConsumerDedupsSameUser(t *testing.T) {
	store := &fakeNotifier{}
	c := NewTaskNotificationConsumer(store)
	e := taskEvent("task.accepted", map[string]any{
		"title":            "x",
		"assignee_user_id": "22222222-2222-2222-2222-222222222222",
		"creator_user_id":  "22222222-2222-2222-2222-222222222222",
	})
	if err := c.Process(context.Background(), e); err != nil {
		t.Fatalf("处理失败: %v", err)
	}
	if len(store.created) != 1 {
		t.Fatalf("同一用户应去重, got %d", len(store.created))
	}
}

func TestConsumerSkipsOnStoreError(t *testing.T) {
	store := &fakeNotifier{err: errors.New("db down")}
	c := NewTaskNotificationConsumer(store)
	e := taskEvent("task.created", map[string]any{
		"title":            "x",
		"assignee_user_id": "22222222-2222-2222-2222-222222222222",
		"creator_user_id":  "33333333-3333-3333-3333-333333333333",
	})
	if err := c.Process(context.Background(), e); err == nil {
		t.Fatal("存储失败应返回错误以触发重试")
	}
}

func TestConsumerToleratesMalformedPayload(t *testing.T) {
	store := &fakeNotifier{}
	c := NewTaskNotificationConsumer(store)
	e := &event.Event{
		ID:            "33333333-3333-3333-3333-333333333333",
		TenantID:      "11111111-1111-1111-1111-111111111111",
		EventType:     "task.created",
		SourceEventID: "task-1:1",
		Payload:       []byte("{not json"),
	}
	if err := c.Process(context.Background(), e); err != nil {
		t.Fatalf("载荷损坏应跳过而非返回错误: %v", err)
	}
}
