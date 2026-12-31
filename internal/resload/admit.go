package resload

import (
	"context"
	"sync"
	"time"
)

// admitter 按类别限制同时执行数。超额时短暂等待，超时后仍放行，避免调度造成业务中断。
type admitter struct {
	mu    sync.Mutex
	cur   map[string]int
	limit map[string]int
}

func newAdmitter(plan Allocation) *admitter {
	a := &admitter{cur: map[string]int{}, limit: map[string]int{}}
	a.Set(plan)
	return a
}

func (a *admitter) Set(plan Allocation) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.limit[ClassRead] = plan.AdmitRead
	a.limit[ClassWrite] = plan.AdmitWrite
	a.limit[ClassBackground] = plan.AdmitBackground
}

func (a *admitter) Acquire(ctx context.Context, class string) func() {
	if a == nil {
		return func() {}
	}
	deadline := time.Now().Add(80 * time.Millisecond)
	// 复用单个 timer：避免每次让行都分配短命定时器（最多 8 次 → 1 次）。
	timer := time.NewTimer(10 * time.Millisecond)
	defer timer.Stop()
	for {
		a.mu.Lock()
		limit := a.limit[class]
		if limit < 1 {
			limit = 1
		}
		if a.cur[class] < limit || time.Now().After(deadline) {
			a.cur[class]++
			a.mu.Unlock()
			return func() {
				a.mu.Lock()
				if a.cur[class] > 0 {
					a.cur[class]--
				}
				a.mu.Unlock()
			}
		}
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			a.mu.Lock()
			a.cur[class]++
			a.mu.Unlock()
			return func() {
				a.mu.Lock()
				if a.cur[class] > 0 {
					a.cur[class]--
				}
				a.mu.Unlock()
			}
		case <-timer.C:
			timer.Reset(10 * time.Millisecond)
		}
	}
}
