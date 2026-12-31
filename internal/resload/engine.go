package resload

import (
	"context"
	"database/sql"
	"net/http"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// Options 描述调度器启动参数。
type Options struct {
	Interval    time.Duration
	PoolMax     int
	MaxInFlight int
	MemoryMiB   int64
	Writer      *sql.DB
	Reader      *sql.DB
	Enabled     bool
}

// Engine 周期性采集、判定并应用资源倾斜。
type Engine struct {
	opt     Options
	host    *hostSampler
	traffic *Traffic
	store   *Store
	admit   *admitter
	act     *actuator
	bounds  Bounds

	mu         sync.RWMutex
	status     Status
	plan       Allocation
	stable     StableDecision
	pending    *pendingEval
	hasReplica bool
}

type pendingEval struct {
	id     string
	before Snapshot
	prev   Allocation
	due    time.Time
}

// NewEngine 构造按秒级周期采集并调整进程资源配额的调度引擎。
func NewEngine(opt Options, store *Store) *Engine {
	if opt.Interval <= 0 {
		opt.Interval = time.Second
	}
	baseMem := opt.MemoryMiB
	if baseMem <= 0 {
		cur := debug.SetMemoryLimit(-1)
		if cur > 0 && cur < 1<<62 {
			baseMem = cur / (1024 * 1024)
		}
	}
	b := DefaultBounds(opt.PoolMax, opt.MaxInFlight, baseMem)
	plan := BaselineAllocation(b)
	e := &Engine{
		opt: opt, host: newHostSampler(), traffic: NewTraffic(), store: store,
		admit: newAdmitter(plan), act: &actuator{writer: opt.Writer, reader: opt.Reader},
		bounds: b, plan: plan, hasReplica: opt.Reader != nil && opt.Writer != nil && opt.Reader != opt.Writer,
	}
	e.status = Status{Enabled: opt.Enabled, Profile: ProfileBalanced, Direction: "balanced", Allocation: plan, IntervalMs: int(opt.Interval / time.Millisecond)}
	return e
}

func (e *Engine) Traffic() *Traffic { return e.traffic }

func (e *Engine) Status() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.status
}

func (e *Engine) Logs(ctx context.Context, limit int) []Record {
	if e.store == nil {
		return nil
	}
	return e.store.List(ctx, limit)
}

// Middleware 采集请求指标，并按当前类别配额做短暂让行。
func (e *Engine) Middleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if e == nil || !e.opt.Enabled {
			next(w, r)
			return
		}
		class := ClassifyRequest(r.URL.Path, r.Method)
		release := e.admit.Acquire(r.Context(), class)
		defer release()
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next(sw, r)
		e.traffic.Observe(r.URL.Path, r.Method, time.Since(start), sw.code)
	}
}

type statusWriter struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (w *statusWriter) WriteHeader(code int) {
	w.code = code
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Run 以秒级周期执行采集与调度，直到上下文取消。
func (e *Engine) Run(ctx context.Context) {
	if e == nil || !e.opt.Enabled {
		return
	}
	e.host.Sample()
	ticker := time.NewTicker(e.opt.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.tick(ctx)
		}
	}
}

func (e *Engine) tick(ctx context.Context) {
	snap := e.collect(ctx)
	e.finishEval(ctx, snap)

	dec, changed := e.stable.Observe(Classify(snap))
	e.mu.Lock()
	prev := e.plan
	next := Plan(prev, dec, snap, e.bounds, e.hasReplica)
	e.status.Snapshot = snap
	e.status.Profile = dec.Profile
	e.status.Direction = dec.Direction
	e.status.Reason = dec.Reason
	e.status.UpdatedAt = time.Now().UTC()
	apply := changed || !SamePlan(prev, next)
	if !apply {
		e.status.Allocation = prev
		e.mu.Unlock()
		return
	}
	e.plan = next
	e.status.Allocation = next
	e.mu.Unlock()

	applied := e.act.Apply(next)
	e.admit.Set(next)
	rec := Record{
		Profile: dec.Profile, Direction: dec.Direction, Reason: dec.Reason,
		Trigger: snap, Before: prev, After: next, Applied: applied,
		Effect: Effect{Status: "pending", Summary: "等待下一观察窗口验证效果"},
	}
	if e.store != nil {
		saveCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		rec = e.store.Save(saveCtx, rec)
		cancel()
	}
	e.mu.Lock()
	e.pending = &pendingEval{id: rec.ID, before: snap, prev: prev, due: time.Now().Add(2 * time.Second)}
	e.mu.Unlock()
	logx.Infof("资源调度 profile=%s direction=%s reason=%s gomaxprocs=%d read_share=%d write_share=%d",
		dec.Profile, dec.Direction, dec.Reason, next.GOMAXPROCS, next.PoolReadShare, next.PoolWriteShare)
}

func (e *Engine) collect(ctx context.Context) Snapshot {
	host := e.host.Sample()
	rt := e.traffic.Snapshot()
	if e.store != nil {
		qctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
		rt.OutboxPending, rt.TaskPending, rt.UploadPending, rt.SchedulerBusy = e.store.QueueBacklog(qctx)
		cancel()
		rt.QueueBacklog = rt.OutboxPending + rt.TaskPending + rt.UploadPending + rt.SchedulerBusy
	}
	if e.opt.Writer != nil {
		st := e.opt.Writer.Stats()
		rt.PoolOpen = st.OpenConnections
		rt.PoolInUse = st.InUse
		rt.PoolWaitCount = st.WaitCount
		rt.PoolWaitMs = st.WaitDuration.Milliseconds()
	}
	host.GOMAXPROCS = runtime.GOMAXPROCS(0)
	return Snapshot{Host: host, Runtime: rt}
}

func (e *Engine) finishEval(ctx context.Context, now Snapshot) {
	e.mu.Lock()
	p := e.pending
	if p == nil || time.Now().Before(p.due) {
		e.mu.Unlock()
		return
	}
	e.pending = nil
	e.mu.Unlock()

	effect := EvaluateEffect(p.before, now)
	rolled := false
	after := e.Status().Allocation
	if effect.Status == "degraded" {
		restored := clampAllocation(p.prev, e.bounds)
		e.act.Apply(restored)
		e.admit.Set(restored)
		e.mu.Lock()
		e.plan = restored
		e.status.Allocation = restored
		e.mu.Unlock()
		rolled = true
		after = restored
		effect.Summary = "效果变差，已回退到调整前配额"
	}
	if e.store != nil && p.id != "" {
		uctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		e.store.UpdateEffect(uctx, p.id, effect, rolled, after)
		cancel()
	}
}
