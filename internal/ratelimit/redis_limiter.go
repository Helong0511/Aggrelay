package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// LoginKeyPrefix 是登录 IP 限流键的固定前缀，包含业务与版本，避免与其他键冲突。
const LoginKeyPrefix = "aggrelay:ratelimit:login:v1:"

// LoginIdentityKeyPrefix 是登录身份（租户+用户名）限流键前缀，用于跨 IP 撞码防护。
const LoginIdentityKeyPrefix = "aggrelay:ratelimit:login-id:v1:"

// degradedLogInterval 限制 Redis 故障日志频率，避免故障期间刷屏。
const degradedLogInterval = 30 * time.Second

// ScriptRunner 抽象 Redis Lua 脚本执行，便于测试替换。
type ScriptRunner interface {
	EvalInt(ctx context.Context, script string, keys []string, args ...any) (int, error)
}

// tokenBucketScript 在 Redis 内用服务器时间完成原子令牌桶判定，返回 1 放行、0 拒绝。
const tokenBucketScript = `
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])
local now_parts = redis.call('TIME')
local now = tonumber(now_parts[1]) + tonumber(now_parts[2]) / 1000000
local state = redis.call('HMGET', KEYS[1], 'tokens', 'ts')
local tokens = tonumber(state[1])
local ts = tonumber(state[2])
if tokens == nil then
  tokens = burst
  ts = now
else
  local elapsed = now - ts
  if elapsed > 0 then
    tokens = math.min(burst, tokens + elapsed * rate)
  end
  ts = now
end
local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end
redis.call('HSET', KEYS[1], 'tokens', tokens)
redis.call('HSET', KEYS[1], 'ts', ts)
redis.call('PEXPIRE', KEYS[1], ttl)
return allowed
`

// FailureMode 描述 Redis 不可用时的降级策略。
type FailureMode int

const (
	// FailureFallback 降级到进程内令牌桶（多实例时额度近似放大为 N 倍）。
	FailureFallback FailureMode = iota
	// FailureClosed 直接失败关闭，由中间件返回 503，适合登录/MFA 等高风险端点。
	FailureClosed
)

// ErrRedisUnavailable 表示共享限流后端不可用且策略为失败关闭。
var ErrRedisUnavailable = errors.New("共享限流服务不可用")

// RedisLimiter 使用 Redis 共享令牌桶，多实例之间共享同一份计数。
// 默认在 Redis 故障时降级为进程内令牌桶；登录等认证端点应使用 FailureClosed。
// 连续失败达到阈值后熔断，冷却期内不再访问 Redis，避免故障期间请求反复等待超时。
type RedisLimiter struct {
	runner      ScriptRunner
	fallback    *Limiter
	prefix      string
	rate        float64
	burst       float64
	ttl         time.Duration
	failureMode FailureMode
	breaker     redisBreaker

	logMu   sync.Mutex
	lastLog time.Time
	now     func() time.Time
}

// NewRedis 构造 Redis 限流器。prefix 必须非空且包含业务作用域。
// ratePerSecond 为每秒补充令牌数，burst 为桶容量，maxKeys 约束降级限流器的内存上限。
func NewRedis(runner ScriptRunner, ratePerSecond float64, burst, maxKeys int, prefix string) (*RedisLimiter, error) {
	if runner == nil {
		return nil, fmt.Errorf("%w: Redis 脚本执行器不能为空", ErrInvalidConfig)
	}
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil, fmt.Errorf("%w: 限流键前缀不能为空", ErrInvalidConfig)
	}
	fallback, err := New(ratePerSecond, burst, maxKeys)
	if err != nil {
		return nil, err
	}
	return &RedisLimiter{
		runner:      runner,
		fallback:    fallback,
		prefix:      prefix,
		rate:        ratePerSecond,
		burst:       float64(burst),
		ttl:         refillTTL(ratePerSecond, burst),
		failureMode: FailureFallback,
		now:         time.Now,
	}, nil
}

// WithFailureMode 设置 Redis 故障策略；返回同一实例便于链式配置。
func (r *RedisLimiter) WithFailureMode(mode FailureMode) *RedisLimiter {
	if r == nil {
		return nil
	}
	r.failureMode = mode
	return r
}

// AllowContext 在 Redis 中原子消耗一个令牌。
// FailureFallback：熔断或脚本失败时降级到进程内限流并返回 nil 错误。
// FailureClosed：熔断或脚本失败时返回 ErrRedisUnavailable，由中间件 503 失败关闭。
func (r *RedisLimiter) AllowContext(ctx context.Context, key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	now := r.now()
	if !r.breaker.allow(now) {
		return r.onFailure(key, fmt.Errorf("限流熔断打开"))
	}
	allowed, err := r.runner.EvalInt(ctx, tokenBucketScript, []string{r.prefix + key},
		r.rate, r.burst, r.ttl.Milliseconds())
	if err != nil {
		r.breaker.failure(now)
		return r.onFailure(key, err)
	}
	r.breaker.success()
	return allowed == 1, nil
}

func (r *RedisLimiter) onFailure(key string, cause error) (bool, error) {
	r.logDegraded(cause)
	if r.failureMode == FailureClosed {
		return false, fmt.Errorf("%w: %v", ErrRedisUnavailable, cause)
	}
	return r.fallback.Allow(key), nil
}

// FallbackLen 返回降级限流器中的桶数量，仅用于测试与诊断。
func (r *RedisLimiter) FallbackLen() int { return r.fallback.Len() }

func (r *RedisLimiter) logDegraded(err error) {
	now := r.now()
	r.logMu.Lock()
	defer r.logMu.Unlock()
	if now.Sub(r.lastLog) < degradedLogInterval {
		return
	}
	r.lastLog = now
	logx.Errorf("Redis 限流不可用，降级为进程内限流: %v", err)
}

// refillTTL 让空闲键在桶回满后再保留一分钟，随后由 Redis 自动过期。
func refillTTL(ratePerSecond float64, burst int) time.Duration {
	if ratePerSecond <= 0 || burst < 1 {
		return time.Minute
	}
	seconds := math.Ceil(float64(burst) / ratePerSecond)
	return time.Duration(seconds)*time.Second + time.Minute
}
