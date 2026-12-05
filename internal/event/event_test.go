package event

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func sampleEvent() *Event {
	return &Event{
		TenantID:      uuid.NewString(),
		EventType:     "task.created",
		EventVersion:  1,
		SourceSystem:  "aggrelay-api",
		SourceEventID: "task-1:1",
		AggregateType: "task",
		AggregateID:   uuid.NewString(),
		Payload:       json.RawMessage(`{"task_id":"x"}`),
	}
}

func TestNewEventFillsDefaults(t *testing.T) {
	e := sampleEvent()
	if err := New(e); err != nil {
		t.Fatalf("合法事件不应失败: %v", err)
	}
	if e.ID == "" || e.Status != StatusPending || e.OccurredAt.IsZero() || e.AvailableAt.IsZero() {
		t.Fatalf("默认值未填充: %+v", e)
	}
	if _, err := uuid.Parse(e.ID); err != nil {
		t.Fatalf("生成的事件标识不是 UUID: %v", err)
	}
}

func TestNewEventRejectsInvalidFields(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Event)
	}{
		{"非 UUID 租户", func(e *Event) { e.TenantID = "tenant" }},
		{"事件类型含大写", func(e *Event) { e.EventType = "Task.Created" }},
		{"事件类型为空", func(e *Event) { e.EventType = "" }},
		{"版本号为负", func(e *Event) { e.EventVersion = -1 }},
		{"来源系统含空格", func(e *Event) { e.SourceSystem = "agg relay" }},
		{"来源事件标识含换行", func(e *Event) { e.SourceEventID = "a\nb" }},
		{"聚合类型为空", func(e *Event) { e.AggregateType = "" }},
		{"载荷非法", func(e *Event) { e.Payload = json.RawMessage("{") }},
		{"载荷过大", func(e *Event) {
			payload := make([]byte, maxPayloadBytes+1)
			for i := range payload {
				payload[i] = 'a'
			}
			e.Payload = json.RawMessage(`"` + string(payload) + `"`)
		}},
		{"状态非 pending", func(e *Event) { e.Status = StatusDelivered }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := sampleEvent()
			tc.mutate(e)
			if err := New(e); !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("期望 ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestValidStatus(t *testing.T) {
	for _, status := range []string{StatusPending, StatusDelivering, StatusDelivered, StatusFailed, StatusDead} {
		if !ValidStatus(status) {
			t.Fatalf("状态应合法: %s", status)
		}
	}
	for _, status := range []string{"", "unknown", "PENDING"} {
		if ValidStatus(status) {
			t.Fatalf("状态不应合法: %s", status)
		}
	}
}

func TestNewInboxFillsDefaultsAndValidates(t *testing.T) {
	in := &InboxEvent{
		TenantID:     uuid.NewString(),
		ConsumerName: "aggrelay.core",
		EventID:      "evt-1",
		SourceSystem: "aggrelay-api",
		EventType:    "task.created",
		EventVersion: 1,
	}
	if err := NewInbox(in); err != nil {
		t.Fatalf("合法入站事件不应失败: %v", err)
	}
	if in.ID == "" || in.Status != "received" {
		t.Fatalf("入站默认值未填充: %+v", in)
	}

	in.ConsumerName = "Bad Consumer"
	if err := NewInbox(in); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("非法消费者名应被拒绝, got %v", err)
	}
}
