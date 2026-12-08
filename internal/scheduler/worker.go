package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// DefaultPollInterval 是调度轮询默认间隔。
const DefaultPollInterval = 30 * time.Second

// Worker 在领导实例上按 Cron 触发白名单 Handler。
type Worker struct {
	store    *Store
	reg      *Registry
	nodeID   string
	interval time.Duration
	now      func() time.Time

	mu        sync.Mutex
	lastFire  map[string]string // job_key → yyyyMMddHHmm
	cronCache map[string]*CronExpr
}

// NewWorker 构造调度 Worker；interval≤0 时使用默认值。
func NewWorker(store *Store, reg *Registry, nodeID string, interval time.Duration) *Worker {
	if interval <= 0 {
		interval = DefaultPollInterval
	}
	if nodeID == "" {
		nodeID = "node"
	}
	return &Worker{
		store:     store,
		reg:       reg,
		nodeID:    truncate(nodeID, 128),
		interval:  interval,
		now:       time.Now,
		lastFire:  make(map[string]string),
		cronCache: make(map[string]*CronExpr),
	}
}

// Run 阻塞直到 ctx 取消；启动时立即扫描一次。
func (w *Worker) Run(ctx context.Context) {
	if w == nil || w.store == nil || w.reg == nil {
		return
	}
	w.tick(ctx)
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			w.tick(ctx)
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	jobs, err := w.store.ListJobs(ctx)
	if err != nil {
		if ctx.Err() == nil {
			logx.Errorf("调度轮询列出任务失败: %v", err)
		}
		return
	}
	now := w.now()
	slot := now.Format("200601021504")
	for _, job := range jobs {
		if !job.Enabled {
			continue
		}
		expr, err := w.parsed(job.CronExpr)
		if err != nil {
			logx.Errorf("定时任务 Cron 非法 job=%s: %v", job.JobKey, err)
			continue
		}
		if !expr.Matches(now) {
			continue
		}
		w.mu.Lock()
		if w.lastFire[job.JobKey] == slot {
			w.mu.Unlock()
			continue
		}
		w.lastFire[job.JobKey] = slot
		w.mu.Unlock()

		if _, err := RunOnce(ctx, w.store, w.reg, job.JobKey, w.nodeID); err != nil {
			if ctx.Err() != nil {
				return
			}
			logx.Errorf("定时任务执行失败 job=%s: %v", job.JobKey, err)
		}
	}
}

func (w *Worker) parsed(expr string) (*CronExpr, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if c, ok := w.cronCache[expr]; ok {
		return c, nil
	}
	c, err := ParseCron(expr)
	if err != nil {
		return nil, err
	}
	w.cronCache[expr] = c
	return c, nil
}
