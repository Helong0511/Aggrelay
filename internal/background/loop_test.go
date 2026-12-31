package background

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunTickerExecutesImmediatelyAndStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunTicker(ctx, 5*time.Millisecond, func(context.Context) {
			calls.Add(1)
		})
	}()
	deadline := time.Now().Add(time.Second)
	for calls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunTicker 未在上下文取消后退出")
	}
	if calls.Load() < 2 {
		t.Fatalf("预期至少执行 2 次，实际 %d 次", calls.Load())
	}
	afterCancel := calls.Load()
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != afterCancel {
		t.Fatalf("取消后仍继续执行: %d -> %d", afterCancel, calls.Load())
	}
}

func TestRunTickerAfterFirstWaitsForFirstTick(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const interval = 100 * time.Millisecond
	started := make(chan struct{})
	fired := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		RunTickerAfterFirst(ctx, interval, func(context.Context) {
			select {
			case fired <- struct{}{}:
			default:
			}
		})
	}()
	<-started
	select {
	case <-fired:
		t.Fatal("RunTickerAfterFirst 不应立即执行")
	case <-time.After(interval / 3):
	}
	select {
	case <-fired:
	case <-time.After(time.Second):
		t.Fatal("周期触发未执行")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunTickerAfterFirst 未在上下文取消后退出")
	}
}

func TestRunTickerIgnoresNonPositiveInterval(t *testing.T) {
	var calls atomic.Int32
	fn := func(context.Context) { calls.Add(1) }
	RunTicker(context.Background(), 0, fn)
	RunTickerAfterFirst(context.Background(), -time.Second, fn)
	if calls.Load() != 0 {
		t.Fatalf("非正间隔不应执行回调，实际 %d 次", calls.Load())
	}
}
