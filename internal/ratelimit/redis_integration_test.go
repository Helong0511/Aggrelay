package ratelimit

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// redisScriptRunner 用真实 go-redis 客户端执行 Lua 脚本，验证生产路径。
type redisScriptRunner struct{ client *redis.Client }

func (r redisScriptRunner) EvalInt(ctx context.Context, script string, keys []string, args ...any) (int, error) {
	return r.client.Eval(ctx, script, keys, args...).Int()
}

// openIntegrationRedis 连接真实 Redis；未设置 AGGRELAY_TEST_REDIS_ADDR 时跳过，
// 保证默认 go test 不依赖外部服务。
func openIntegrationRedis(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("AGGRELAY_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("未设置 AGGRELAY_TEST_REDIS_ADDR，跳过真实 Redis 集成测试")
	}
	client := redis.NewClient(&redis.Options{
		Addr:         addr,
		DialTimeout:  500 * time.Millisecond,
		ReadTimeout:  500 * time.Millisecond,
		WriteTimeout: 500 * time.Millisecond,
		MaxRetries:   0,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		t.Fatalf("连接测试 Redis 失败: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestIntegrationRedisLimiterSharedBucket 验证多实例共享同一 Redis 令牌桶，
// 令牌由 Lua 脚本按服务器时间原子扣减，且键带过期时间。
func TestIntegrationRedisLimiterSharedBucket(t *testing.T) {
	client := openIntegrationRedis(t)
	runner := redisScriptRunner{client: client}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	prefix := "aggrelay:test:rl:" + uuid.NewString() + ":"
	t.Cleanup(func() {
		keys, _ := client.Keys(context.Background(), prefix+"*").Result()
		if len(keys) > 0 {
			_ = client.Del(context.Background(), keys...).Err()
		}
	})

	// 两个限流器实例共用同一前缀，模拟多进程共享计数；速率极低避免测试期间回填。
	first, err := NewRedis(runner, 0.2, 3, 100, prefix)
	if err != nil {
		t.Fatalf("构造第一个限流器失败: %v", err)
	}
	second, err := NewRedis(runner, 0.2, 3, 100, prefix)
	if err != nil {
		t.Fatalf("构造第二个限流器失败: %v", err)
	}

	for i := 0; i < 3; i++ {
		allowed, err := first.AllowContext(ctx, "203.0.113.7")
		if err != nil || !allowed {
			t.Fatalf("突发额度内第 %d 次应放行，allowed=%v err=%v", i+1, allowed, err)
		}
	}
	allowed, err := second.AllowContext(ctx, "203.0.113.7")
	if err != nil {
		t.Fatalf("共享桶判定不应返回错误: %v", err)
	}
	if allowed {
		t.Fatal("另一实例应看到共享桶已耗尽并拒绝")
	}

	// 不同客户端键相互独立。
	if allowed, err := second.AllowContext(ctx, "203.0.113.8"); err != nil || !allowed {
		t.Fatalf("不同键应独立计数并放行，allowed=%v err=%v", allowed, err)
	}

	ttl, err := client.TTL(ctx, prefix+"203.0.113.7").Result()
	if err != nil {
		t.Fatalf("查询限流键 TTL 失败: %v", err)
	}
	if ttl <= 0 {
		t.Fatalf("限流键必须带正数过期时间，实际 %v", ttl)
	}
}

// TestIntegrationRedisLimiterDegradesWhenUnavailable 验证真实连接失败时
// 自动降级为进程内限流且不向上返回错误。
func TestIntegrationRedisLimiterDegradesWhenUnavailable(t *testing.T) {
	// 指向未监听端口，模拟 Redis 不可用；关闭重试避免测试等待。
	client := redis.NewClient(&redis.Options{
		Addr:         "127.0.0.1:6399",
		DialTimeout:  50 * time.Millisecond,
		ReadTimeout:  50 * time.Millisecond,
		WriteTimeout: 50 * time.Millisecond,
		MaxRetries:   -1,
	})
	t.Cleanup(func() { _ = client.Close() })

	limiter, err := NewRedis(redisScriptRunner{client: client}, 1, 1, 10, "aggrelay:test:degraded:")
	if err != nil {
		t.Fatalf("构造限流器失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	allowed, err := limiter.AllowContext(ctx, "203.0.113.9")
	if err != nil || !allowed {
		t.Fatalf("降级后突发额度内应放行，allowed=%v err=%v", allowed, err)
	}
	allowed, err = limiter.AllowContext(ctx, "203.0.113.9")
	if err != nil || allowed {
		t.Fatalf("降级额度耗尽后应拒绝，allowed=%v err=%v", allowed, err)
	}
	if limiter.FallbackLen() != 1 {
		t.Fatalf("降级限流器应记录 1 个 key，实际 %d", limiter.FallbackLen())
	}
}
