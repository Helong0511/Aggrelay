// Package background 提供统一语义的后台周期任务循环。
package background

import (
	"context"
	"time"
)

// RunTicker 立即执行一次 fn，随后按 interval 周期执行，直到 ctx 取消。
// 每次 tick 触发前再次检查 ctx，避免取消与 tick 同时到达时多跑一轮。
func RunTicker(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	if interval <= 0 {
		return
	}
	fn(ctx)
	RunTickerAfterFirst(ctx, interval, fn)
}

// RunTickerAfterFirst 按 interval 周期执行 fn，直到 ctx 取消；启动时不立即执行。
func RunTickerAfterFirst(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			fn(ctx)
		}
	}
}
