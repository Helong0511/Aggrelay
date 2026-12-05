// Package ratelimit 提供进程内、有界内存的令牌桶限流。
package ratelimit

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// sweepInterval 是清理满桶的最小间隔，避免每次请求都全表扫描。
	sweepInterval = time.Minute
)

var (
	// ErrInvalidConfig 表示限流参数非法。
	ErrInvalidConfig = errors.New("限流配置无效")
)

// bucket 是单个 key 的令牌桶状态。
type bucket struct {
	tokens float64
	last   time.Time
}

// Limiter 按 key 维护令牌桶。桶数量有上限，超限拒绝新 key，避免内存被耗尽。
type Limiter struct {
	mu            sync.Mutex
	buckets       map[string]*bucket
	rate          float64
	burst         float64
	maxKeys       int
	now           func() time.Time
	lastSweep     time.Time
	sweepInterval time.Duration
}

// New 构造限流器。ratePerSecond 为每秒补充令牌数，burst 为桶容量，maxKeys 为 key 上限。
func New(ratePerSecond float64, burst, maxKeys int) (*Limiter, error) {
	if ratePerSecond <= 0 || burst < 1 || maxKeys < 1 {
		return nil, ErrInvalidConfig
	}
	return &Limiter{
		buckets:       make(map[string]*bucket),
		rate:          ratePerSecond,
		burst:         float64(burst),
		maxKeys:       maxKeys,
		now:           time.Now,
		sweepInterval: sweepInterval,
	}, nil
}

// Allow 尝试为 key 消耗一个令牌。key 为空或未知 key 超过上限时返回 false。
func (l *Limiter) Allow(key string) bool {
	if key == "" {
		return false
	}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= l.sweepInterval {
		l.sweepLocked(now)
	}

	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			// 先尝试回收已满的桶，仍超限则拒绝新 key，不淘汰活跃桶。
			l.sweepLocked(now)
			if len(l.buckets) >= l.maxKeys {
				return false
			}
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}

	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * l.rate
		if b.tokens > l.burst {
			b.tokens = l.burst
		}
	}
	b.last = now

	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// Len 返回当前桶数量，仅用于测试与诊断。
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// AllowContext 提供与 Redis 限流器一致的接口。进程内判定不会失败，
// 因此错误恒为 nil。
func (l *Limiter) AllowContext(_ context.Context, key string) (bool, error) {
	return l.Allow(key), nil
}

// sweepLocked 删除已回满的桶，其状态与不存在等价。调用方必须持有写锁。
func (l *Limiter) sweepLocked(now time.Time) {
	l.lastSweep = now
	for key, b := range l.buckets {
		tokens := b.tokens
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			tokens += elapsed * l.rate
		}
		if tokens >= l.burst {
			delete(l.buckets, key)
		}
	}
}
