package event

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeWorkerStore struct {
	claimed   []*Event
	claimErr  error
	delivered []string
	failed    []failedCall
}

type failedCall struct {
	id      string
	message string
	retryAt time.Time
	dead    bool
}

func (f *fakeWorkerStore) ClaimBatch(_ context.Context, _ int, _ time.Duration) ([]*Event, error) {
	return f.claimed, f.claimErr
}
func (f *fakeWorkerStore) MarkDelivered(_ context.Context, id string, _ time.Time) error {
	f.delivered = append(f.delivered, id)
	return nil
}
func (f *fakeWorkerStore) MarkFailed(_ context.Context, id, message string, retryAt, _ time.Time, dead bool) error {
	f.failed = append(f.failed, failedCall{id: id, message: message, retryAt: retryAt, dead: dead})
	return nil
}

type fakeConsumer struct {
	name    string
	handles []string
	err     error
	calls   int
	lastID  string
}

func (c *fakeConsumer) Name() string { return c.name }
func (c *fakeConsumer) Handles(eventType string) bool {
	for _, t := range c.handles {
		if eventType == t {
			return true
		}
	}
	return false
}
func (c *fakeConsumer) Process(_ context.Context, e *Event) error {
	c.calls++
	c.lastID = e.ID
	return c.err
}

func workerSampleEvent(attempts int) *Event {
	lease := time.Now().UTC().Add(time.Minute)
	return &Event{
		ID:            "11111111-1111-1111-1111-111111111111",
		TenantID:      "22222222-2222-2222-2222-222222222222",
		EventType:     "task.created",
		EventVersion:  1,
		SourceSystem:  "test",
		SourceEventID: "src-1",
		AggregateType: "task",
		AggregateID:   "agg-1",
		Status:        StatusDelivering,
		Attempts:      attempts,
		AvailableAt:   time.Now().UTC(),
		LockedUntil:   &lease,
		OccurredAt:    time.Now().UTC(),
		CreatedAt:     time.Now().UTC(),
	}
}

func TestNewWorkerValidation(t *testing.T) {
	if _, err := NewWorker(nil, nil); err == nil {
		t.Fatal("store 为空应失败")
	}
	cases := []struct {
		name string
		opts []WorkerOption
	}{
		{"轮询间隔过小", []WorkerOption{WithPollInterval(50 * time.Millisecond)}},
		{"轮询间隔过大", []WorkerOption{WithPollInterval(120 * time.Second)}},
		{"批次为零", []WorkerOption{WithBatchSize(0)}},
		{"批次超限", []WorkerOption{WithBatchSize(MaxListLimit + 1)}},
		{"租约过小", []WorkerOption{WithLease(500 * time.Millisecond)}},
		{"最大重试为零", []WorkerOption{WithMaxAttempts(0)}},
		{"退避基数过小", []WorkerOption{WithBackoff(500*time.Millisecond, time.Second)}},
		{"退避上限小于基数", []WorkerOption{WithBackoff(2*time.Second, time.Second)}},
	}
	store := &fakeWorkerStore{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewWorker(store, nil, tc.opts...); err == nil {
				t.Fatalf("%s 应校验失败", tc.name)
			}
		})
	}
}

func TestWorkerDeliversSuccess(t *testing.T) {
	store := &fakeWorkerStore{claimed: []*Event{workerSampleEvent(1)}}
	consumer := &fakeConsumer{name: "c", handles: []string{"task.created"}}
	w, err := NewWorker(store, []Consumer{consumer})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	w.deliver(context.Background(), workerSampleEvent(1))
	if len(store.delivered) != 1 || store.delivered[0] != workerSampleEvent(1).ID {
		t.Fatalf("应标记已投递一次, got %v", store.delivered)
	}
	if len(store.failed) != 0 || consumer.calls != 1 {
		t.Fatalf("不应失败且消费者应被调用一次, failed=%v calls=%d", store.failed, consumer.calls)
	}
}

func TestWorkerNoConsumerMarksDelivered(t *testing.T) {
	store := &fakeWorkerStore{claimed: []*Event{workerSampleEvent(1)}}
	w, _ := NewWorker(store, nil)
	w.deliver(context.Background(), workerSampleEvent(1))
	if len(store.delivered) != 1 || len(store.failed) != 0 {
		t.Fatalf("无消费者应直接标记已投递, delivered=%v failed=%v", store.delivered, store.failed)
	}
}

func TestWorkerFailureBackoff(t *testing.T) {
	store := &fakeWorkerStore{}
	consumer := &fakeConsumer{name: "c", handles: []string{"task.created"}, err: errors.New("boom")}
	w, _ := NewWorker(store, []Consumer{consumer}, WithMaxAttempts(3))
	w.deliver(context.Background(), workerSampleEvent(1))
	if len(store.failed) != 1 || store.failed[0].dead {
		t.Fatalf("应标记为失败而非死信, got %+v", store.failed)
	}
	if !store.failed[0].retryAt.After(time.Now()) {
		t.Fatalf("退避时间应在未来, got %v", store.failed[0].retryAt)
	}
	if len(store.delivered) != 0 {
		t.Fatalf("失败时不应标记已投递")
	}
}

func TestWorkerDeadAfterMaxAttempts(t *testing.T) {
	store := &fakeWorkerStore{}
	consumer := &fakeConsumer{name: "c", handles: []string{"task.created"}, err: errors.New("boom")}
	w, _ := NewWorker(store, []Consumer{consumer}, WithMaxAttempts(2))
	w.deliver(context.Background(), workerSampleEvent(2))
	if len(store.failed) != 1 || !store.failed[0].dead {
		t.Fatalf("达到上限应进入死信, got %+v", store.failed)
	}
}

func TestWorkerMultipleConsumersOneFails(t *testing.T) {
	store := &fakeWorkerStore{}
	ok := &fakeConsumer{name: "ok", handles: []string{"task.created"}}
	bad := &fakeConsumer{name: "bad", handles: []string{"task.created"}, err: errors.New("x")}
	w, _ := NewWorker(store, []Consumer{ok, bad})
	w.deliver(context.Background(), workerSampleEvent(1))
	if ok.calls != 1 || bad.calls != 1 {
		t.Fatalf("两个消费者都应被调用, ok=%d bad=%d", ok.calls, bad.calls)
	}
	if len(store.failed) != 1 || len(store.delivered) != 0 {
		t.Fatalf("任一失败应整体标记失败, failed=%v delivered=%v", store.failed, store.delivered)
	}
}

func TestWorkerContextCanceledDoesNotMarkFailed(t *testing.T) {
	store := &fakeWorkerStore{}
	consumer := &fakeConsumer{name: "c", handles: []string{"task.created"}, err: context.Canceled}
	w, _ := NewWorker(store, []Consumer{consumer})
	w.deliver(context.Background(), workerSampleEvent(1))
	if len(store.failed) != 0 || len(store.delivered) != 0 {
		t.Fatalf("上下文取消不应改变状态, failed=%v delivered=%v", store.failed, store.delivered)
	}
}

func TestWorkerBackoffCapped(t *testing.T) {
	w, _ := NewWorker(&fakeWorkerStore{}, nil, WithBackoff(2*time.Second, 10*time.Second))
	if got := w.backoff(5); got != 10*time.Second {
		t.Fatalf("退避应被上限截断, got %v", got)
	}
	if got := w.backoff(2); got != 4*time.Second {
		t.Fatalf("退避应为 4s, got %v", got)
	}
}

func TestConsumerOnlyMatchesHandled(t *testing.T) {
	c := &fakeConsumer{handles: []string{"task.created"}}
	if c.Handles("other.event") {
		t.Fatal("不应匹配未声明类型")
	}
	if !c.Handles("task.created") {
		t.Fatal("应匹配声明类型")
	}
}

func TestSampleEventHasValidStatus(t *testing.T) {
	// 防止测试夹具与状态机漂移。
	for _, s := range []string{StatusPending, StatusDelivering, StatusDelivered, StatusFailed, StatusDead} {
		if !ValidStatus(s) {
			t.Fatalf("状态 %s 应合法", s)
		}
	}
	if ValidStatus("bogus") {
		t.Fatal("非法状态应不通过")
	}
	if !strings.HasPrefix(StatusPending+"x", "pendingx") {
		t.Fatal("状态常量漂移")
	}
}
