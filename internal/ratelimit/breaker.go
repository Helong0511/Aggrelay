package ratelimit

import (
	"sync"
	"time"
)

// 熔断参数。Redis 连续失败达到阈值后打开熔断，冷却期内直接跳过 Redis，
// 冷却结束放行一个探测请求：成功则恢复，失败则重新打开。
const (
	breakerFailureThreshold = 5
	breakerCooldown         = 10 * time.Second
)

// redisBreaker 是仅服务于 Redis 限流的进程内熔断器。
// 打开期间不访问 Redis，直接使用降级限流器，避免故障期间每次请求都等待连接超时。
type redisBreaker struct {
	mu        sync.Mutex
	failures  int
	openUntil time.Time
	probing   bool
}

// allow 判断当前是否允许访问 Redis。冷却结束后只放行一个探测请求。
func (b *redisBreaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openUntil.IsZero() {
		return true
	}
	if now.Before(b.openUntil) {
		return false
	}
	if b.probing {
		return false
	}
	b.probing = true
	return true
}

// success 记录一次成功调用并关闭熔断。
func (b *redisBreaker) success() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failures = 0
	b.openUntil = time.Time{}
	b.probing = false
}

// failure 记录一次失败调用。探测请求失败或连续失败达到阈值时打开熔断。
func (b *redisBreaker) failure(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	wasProbing := b.probing
	b.probing = false
	b.failures++
	if wasProbing || b.failures >= breakerFailureThreshold {
		b.failures = 0
		b.openUntil = now.Add(breakerCooldown)
	}
}
