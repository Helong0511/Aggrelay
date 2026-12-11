package event

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/metrics"
	"aggrelay/internal/resload"
)

// Consumer 消费一条 Outbox 事件。Worker 保证至少投递一次，因此 Process 必须幂等；
// 重复交付不得产生重复副作用。Name 用于日志与（可选的）Inbox 去重标识。
type Consumer interface {
	Name() string
	Handles(eventType string) bool
	Process(ctx context.Context, e *Event) error
}

// WorkerStore 是 Worker 所需的事件存储能力，*PostgresStore 已实现。
type WorkerStore interface {
	ClaimBatch(ctx context.Context, limit int, lease time.Duration) ([]*Event, error)
	MarkDelivered(ctx context.Context, id string, leaseUntil time.Time) error
	MarkFailed(ctx context.Context, id, message string, retryAt, leaseUntil time.Time, dead bool) error
}

const (
	// DefaultWorkerPollInterval 是默认投递轮询间隔。
	DefaultWorkerPollInterval = time.Second
	// DefaultWorkerBatchSize 是默认单次领取条数。
	DefaultWorkerBatchSize = 10
	// DefaultWorkerLease 是默认领取租约。
	DefaultWorkerLease = 60 * time.Second
	// DefaultWorkerMaxAttempts 是默认最大重试次数，达到后进入死信。
	DefaultWorkerMaxAttempts = 10
	// DefaultWorkerBackoffBase 是默认指数退避基数。
	DefaultWorkerBackoffBase = time.Second
	// DefaultWorkerBackoffMax 是默认指数退避上限。
	DefaultWorkerBackoffMax = time.Hour
)

// Worker 周期性领取并投递 Outbox 事件，失败按指数退避重试，超限进入死信。
type Worker struct {
	store        WorkerStore
	consumers    []Consumer
	pollInterval time.Duration
	batchSize    int
	lease        time.Duration
	maxAttempts  int
	backoffBase  time.Duration
	backoffMax   time.Duration
}

// WorkerOption 调整 Worker 参数。
type WorkerOption func(*Worker)

// WithPollInterval 设置轮询间隔，范围 100 毫秒到 60 秒。
func WithPollInterval(d time.Duration) WorkerOption {
	return func(w *Worker) { w.pollInterval = d }
}

// WithBatchSize 设置单次领取条数，范围 1 到 100。
func WithBatchSize(n int) WorkerOption {
	return func(w *Worker) { w.batchSize = n }
}

// WithLease 设置领取租约，范围 1 秒到 1 小时。
func WithLease(d time.Duration) WorkerOption {
	return func(w *Worker) { w.lease = d }
}

// WithMaxAttempts 设置最大重试次数，范围 1 到 100。
func WithMaxAttempts(n int) WorkerOption {
	return func(w *Worker) { w.maxAttempts = n }
}

// WithBackoff 设置退避基数与上限。
func WithBackoff(base, max time.Duration) WorkerOption {
	return func(w *Worker) { w.backoffBase = base; w.backoffMax = max }
}

// NewWorker 构造投递 Worker；store 与至少一个消费者为空时返回错误。
func NewWorker(store WorkerStore, consumers []Consumer, opts ...WorkerOption) (*Worker, error) {
	if store == nil {
		return nil, errors.New("Worker 存储不能为空")
	}
	w := &Worker{
		store:        store,
		consumers:    append([]Consumer(nil), consumers...),
		pollInterval: DefaultWorkerPollInterval,
		batchSize:    DefaultWorkerBatchSize,
		lease:        DefaultWorkerLease,
		maxAttempts:  DefaultWorkerMaxAttempts,
		backoffBase:  DefaultWorkerBackoffBase,
		backoffMax:   DefaultWorkerBackoffMax,
	}
	for _, opt := range opts {
		opt(w)
	}
	if err := w.validate(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Worker) validate() error {
	if w.pollInterval < 100*time.Millisecond || w.pollInterval > 60*time.Second {
		return fmt.Errorf("%w: 轮询间隔必须在 100ms..60s 之间", ErrInvalidArgument)
	}
	if w.batchSize < 1 || w.batchSize > MaxListLimit {
		return fmt.Errorf("%w: 领取条数必须在 1..%d 之间", ErrInvalidArgument, MaxListLimit)
	}
	if w.lease < time.Second || w.lease > time.Hour {
		return fmt.Errorf("%w: 租约必须在 1s..1h 之间", ErrInvalidArgument)
	}
	if w.maxAttempts < 1 || w.maxAttempts > 100 {
		return fmt.Errorf("%w: 最大重试次数必须在 1..100 之间", ErrInvalidArgument)
	}
	if w.backoffBase < time.Second || w.backoffBase > time.Minute {
		return fmt.Errorf("%w: 退避基数必须在 1s..60s 之间", ErrInvalidArgument)
	}
	if w.backoffMax < w.backoffBase || w.backoffMax > time.Hour {
		return fmt.Errorf("%w: 退避上限必须不小于基数且不超过 1h", ErrInvalidArgument)
	}
	return nil
}

// Run 启动投递循环，直到 ctx 取消。优雅关闭时不把进行中的事件误标为失败，
// 租约到期后会被下一轮重新领取。
func (w *Worker) Run(ctx context.Context) {
	logx.Infof("事件投递 Worker 启动: 轮询间隔=%s 批次=%d 租约=%s 最大重试=%d",
		w.pollInterval, w.batchSize, w.lease, w.maxAttempts)
	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logx.Info("事件投递 Worker 已停止")
			return
		case <-ticker.C:
			w.tick(ctx)
		}
	}
}

// tick 领取并投递一批事件。
func (w *Worker) tick(ctx context.Context) {
	batch := w.batchSize
	if n := resload.BackgroundBatch(); n > 0 {
		batch = n
	}
	if batch > 32 {
		batch = 32
	}
	events, err := w.store.ClaimBatch(ctx, batch, w.lease)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			logx.Errorf("领取事件失败: %v", err)
		}
		return
	}
	for _, e := range events {
		if ctx.Err() != nil {
			return
		}
		w.deliver(ctx, e)
	}
}

// deliver 把一条事件分发给匹配的消费者；全部成功标记已投递，任一失败标记失败或死信。
func (w *Worker) deliver(ctx context.Context, e *Event) {
	matched := false
	var firstErr error
	for _, c := range w.consumers {
		if !c.Handles(e.EventType) {
			continue
		}
		matched = true
		if err := c.Process(ctx, e); err != nil {
			if errors.Is(err, context.Canceled) {
				// 关闭过程中不改变状态，留待租约到期后重投。
				return
			}
			if firstErr == nil {
				firstErr = err
			}
			logx.Errorf("事件 %s 消费者 %s 投递失败: %v", e.ID, c.Name(), err)
		}
	}
	if firstErr != nil {
		w.handleFailure(ctx, e, firstErr)
		return
	}
	leaseUntil, ok := leaseFence(e)
	if !ok {
		logx.Errorf("事件 %s 缺少租约 fencing，拒绝改写状态", e.ID)
		return
	}
	if !matched {
		// 没有消费者匹配：直接标记已投递，避免事件永久停留在 pending。
		if err := w.store.MarkDelivered(ctx, e.ID, leaseUntil); err != nil && !errors.Is(err, context.Canceled) {
			logx.Errorf("标记无主事件 %s 已投递失败: %v", e.ID, err)
		}
		return
	}
	if err := w.store.MarkDelivered(ctx, e.ID, leaseUntil); err != nil {
		if !errors.Is(err, context.Canceled) {
			logx.Errorf("标记事件 %s 已投递失败: %v", e.ID, err)
		}
		return
	}
	metrics.EventDelivered()
}

func (w *Worker) handleFailure(ctx context.Context, e *Event, cause error) {
	leaseUntil, ok := leaseFence(e)
	if !ok {
		logx.Errorf("事件 %s 缺少租约 fencing，拒绝标记失败", e.ID)
		return
	}
	dead := e.Attempts >= w.maxAttempts
	retryAt := time.Now().UTC().Add(w.backoff(e.Attempts))
	if err := w.store.MarkFailed(ctx, e.ID, cause.Error(), retryAt, leaseUntil, dead); err != nil {
		if !errors.Is(err, context.Canceled) {
			logx.Errorf("标记事件 %s 失败状态失败: %v", e.ID, err)
		}
		return
	}
	if dead {
		metrics.EventDead()
		logx.Errorf("事件 %s 达到最大重试次数，进入死信", e.ID)
	} else {
		metrics.EventFailed()
	}
}

// leaseFence 取出 ClaimBatch 写入的 locked_until，作为后续 Mark* 的 fencing token。
func leaseFence(e *Event) (time.Time, bool) {
	if e == nil || e.LockedUntil == nil || e.LockedUntil.IsZero() {
		return time.Time{}, false
	}
	return e.LockedUntil.UTC(), true
}

// backoff 按 attempts 计算指数退避，上限截断并防止移位溢出。
func (w *Worker) backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	shift := attempts - 1
	if shift > 30 {
		return w.backoffMax
	}
	d := w.backoffBase << shift
	if d <= 0 || d > w.backoffMax {
		return w.backoffMax
	}
	return d
}
