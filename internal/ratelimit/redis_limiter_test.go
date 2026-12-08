package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeRunner struct {
	result int
	err    error

	calls  int
	script string
	keys   []string
	args   []any
}

func (f *fakeRunner) EvalInt(_ context.Context, script string, keys []string, args ...any) (int, error) {
	f.calls++
	f.script = script
	f.keys = keys
	f.args = args
	return f.result, f.err
}

func TestRedisLimiterUsesSharedScript(t *testing.T) {
	runner := &fakeRunner{result: 1}
	limiter, err := NewRedis(runner, 5, 10, 100, "test:rl:")
	if err != nil {
		t.Fatalf("构造 Redis 限流器失败: %v", err)
	}

	allowed, err := limiter.AllowContext(context.Background(), "203.0.113.7")
	if err != nil {
		t.Fatalf("限流判定不应返回错误: %v", err)
	}
	if !allowed {
		t.Fatal("脚本返回 1 时应放行")
	}
	if runner.calls != 1 {
		t.Fatalf("应调用脚本 1 次，实际 %d", runner.calls)
	}
	if len(runner.keys) != 1 || runner.keys[0] != "test:rl:203.0.113.7" {
		t.Fatalf("限流键应带固定前缀，实际 %v", runner.keys)
	}
	if len(runner.args) != 3 {
		t.Fatalf("脚本参数应为速率、突发与 TTL，实际 %v", runner.args)
	}
	if runner.args[0] != 5.0 || runner.args[1] != 10.0 {
		t.Fatalf("速率与突发参数不匹配: %v", runner.args)
	}
	if ttl, ok := runner.args[2].(int64); !ok || ttl <= 0 {
		t.Fatalf("TTL 必须为正整数，实际 %v", runner.args[2])
	}
	if runner.script == "" {
		t.Fatal("必须下发令牌桶 Lua 脚本")
	}

	runner.result = 0
	allowed, err = limiter.AllowContext(context.Background(), "203.0.113.7")
	if err != nil || allowed {
		t.Fatalf("脚本返回 0 时应拒绝，allowed=%v err=%v", allowed, err)
	}
}

func TestRedisLimiterFallsBackWhenRedisFails(t *testing.T) {
	runner := &fakeRunner{err: errors.New("connection refused")}
	limiter, err := NewRedis(runner, 0.1, 1, 10, "test:rl:")
	if err != nil {
		t.Fatalf("构造 Redis 限流器失败: %v", err)
	}

	first, err := limiter.AllowContext(context.Background(), "203.0.113.7")
	if err != nil {
		t.Fatalf("降级判定不应向上返回错误: %v", err)
	}
	if !first {
		t.Fatal("降级限流器突发额度内应放行")
	}
	second, err := limiter.AllowContext(context.Background(), "203.0.113.7")
	if err != nil {
		t.Fatalf("降级判定不应向上返回错误: %v", err)
	}
	if second {
		t.Fatal("降级限流器额度耗尽后应拒绝")
	}
	if limiter.FallbackLen() != 1 {
		t.Fatalf("降级限流器应记录 1 个 key，实际 %d", limiter.FallbackLen())
	}
	if runner.calls != 2 {
		t.Fatalf("每次判定都应尝试 Redis，实际 %d 次", runner.calls)
	}
}

func TestRedisLimiterRejectsEmptyKeyWithoutRedis(t *testing.T) {
	runner := &fakeRunner{result: 1}
	limiter, err := NewRedis(runner, 5, 10, 100, "test:rl:")
	if err != nil {
		t.Fatalf("构造 Redis 限流器失败: %v", err)
	}

	if allowed, err := limiter.AllowContext(context.Background(), ""); allowed || err != nil {
		t.Fatalf("空 key 应直接拒绝，allowed=%v err=%v", allowed, err)
	}
	if runner.calls != 0 {
		t.Fatal("空 key 不应访问 Redis")
	}
}

func TestRedisLimiterFailClosedOnRedisFailure(t *testing.T) {
	runner := &fakeRunner{err: errors.New("connection refused")}
	limiter, err := NewRedis(runner, 0.1, 1, 10, "test:rl:")
	if err != nil {
		t.Fatalf("构造 Redis 限流器失败: %v", err)
	}
	limiter.WithFailureMode(FailureClosed)

	allowed, err := limiter.AllowContext(context.Background(), "203.0.113.7")
	if allowed || !errors.Is(err, ErrRedisUnavailable) {
		t.Fatalf("失败关闭应拒绝并返回 ErrRedisUnavailable, allowed=%v err=%v", allowed, err)
	}
	if limiter.FallbackLen() != 0 {
		t.Fatal("失败关闭模式不得写入进程内降级桶")
	}
}

func TestNewRedisRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name   string
		runner ScriptRunner
		rate   float64
		burst  int
		max    int
		prefix string
	}{
		{name: "缺少执行器", rate: 5, burst: 10, max: 100, prefix: "p:"},
		{name: "空前缀", runner: &fakeRunner{}, rate: 5, burst: 10, max: 100, prefix: " "},
		{name: "速率非法", runner: &fakeRunner{}, rate: 0, burst: 10, max: 100, prefix: "p:"},
		{name: "突发非法", runner: &fakeRunner{}, rate: 5, burst: 0, max: 100, prefix: "p:"},
		{name: "key 上限非法", runner: &fakeRunner{}, rate: 5, burst: 10, max: 0, prefix: "p:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewRedis(tc.runner, tc.rate, tc.burst, tc.max, tc.prefix); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("应返回 ErrInvalidConfig, got %v", err)
			}
		})
	}
}

func TestRefillTTL(t *testing.T) {
	if got := refillTTL(1, 10); got != 70*time.Second {
		t.Fatalf("每秒 1 个、突发 10 的 TTL 期望 70s，实际 %v", got)
	}
	if got := refillTTL(5, 10); got != 62*time.Second {
		t.Fatalf("每秒 5 个、突发 10 的 TTL 期望 62s，实际 %v", got)
	}
	if got := refillTTL(0, 10); got != time.Minute {
		t.Fatalf("非法速率应回退到 1 分钟，实际 %v", got)
	}
}
