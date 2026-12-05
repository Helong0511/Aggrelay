package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRedisBreakerOpensAfterThresholdFailures(t *testing.T) {
	var b redisBreaker
	now := time.Unix(0, 0)

	for i := 0; i < breakerFailureThreshold-1; i++ {
		if !b.allow(now) {
			t.Fatalf("第 %d 次失败前不应熔断", i+1)
		}
		b.failure(now)
	}
	if !b.allow(now) {
		t.Fatal("失败次数未达阈值时不应熔断")
	}
	b.failure(now)
	if b.allow(now) {
		t.Fatal("连续失败达到阈值后应熔断")
	}

	if b.allow(now.Add(breakerCooldown - time.Millisecond)) {
		t.Fatal("冷却期内不应放行")
	}
	if !b.allow(now.Add(breakerCooldown)) {
		t.Fatal("冷却结束应放行一个探测请求")
	}
	if b.allow(now.Add(breakerCooldown)) {
		t.Fatal("探测进行中不得放行并发请求")
	}

	b.success()
	if !b.allow(now.Add(breakerCooldown)) {
		t.Fatal("探测成功后应恢复放行")
	}
}

func TestRedisBreakerProbeFailureReopens(t *testing.T) {
	var b redisBreaker
	now := time.Unix(0, 0)
	for i := 0; i < breakerFailureThreshold; i++ {
		b.failure(now)
	}
	if b.allow(now) {
		t.Fatal("达到阈值后应熔断")
	}

	probeAt := now.Add(breakerCooldown)
	if !b.allow(probeAt) {
		t.Fatal("冷却结束应放行探测请求")
	}
	b.failure(probeAt)
	if b.allow(probeAt) {
		t.Fatal("探测失败应立即重新熔断")
	}
	if b.allow(probeAt.Add(breakerCooldown - time.Millisecond)) {
		t.Fatal("重新熔断后冷却期内不应放行")
	}
}

func TestRedisLimiterSkipsRedisWhileBreakerOpen(t *testing.T) {
	runner := &fakeRunner{result: 1, err: errors.New("connection refused")}
	limiter, err := NewRedis(runner, 0.1, 1, 10, "test:rl:")
	if err != nil {
		t.Fatalf("构造 Redis 限流器失败: %v", err)
	}
	now := time.Unix(0, 0)
	limiter.now = func() time.Time { return now }

	for i := 0; i < breakerFailureThreshold; i++ {
		if _, err := limiter.AllowContext(context.Background(), "203.0.113.7"); err != nil {
			t.Fatalf("降级判定不应向上返回错误: %v", err)
		}
	}
	if runner.calls != breakerFailureThreshold {
		t.Fatalf("熔断前每次都应访问 Redis，实际 %d 次", runner.calls)
	}

	allowed, err := limiter.AllowContext(context.Background(), "203.0.113.7")
	if err != nil {
		t.Fatalf("熔断期间降级判定不应向上返回错误: %v", err)
	}
	if allowed {
		t.Fatal("降级限流器额度已耗尽，应拒绝")
	}
	if runner.calls != breakerFailureThreshold {
		t.Fatalf("熔断期间不应访问 Redis，实际 %d 次", runner.calls)
	}

	now = now.Add(breakerCooldown)
	if _, err := limiter.AllowContext(context.Background(), "203.0.113.7"); err != nil {
		t.Fatalf("探测降级判定不应向上返回错误: %v", err)
	}
	if runner.calls != breakerFailureThreshold+1 {
		t.Fatalf("冷却结束后应放行一次探测，实际访问 %d 次", runner.calls)
	}
}
