// Guard 提供缓存读路径的三类基础防护（穿透 / 击穿 / 雪崩）与写路径的失效纪律。
//
// 用法边界（务必连同 docs/standards/并发缓存与分页一致性规范.md 一起阅读）：
//   - 本组件是**进程内**防护，不替代 Redis 分布式锁或跨实例一致性；
//   - 项目当前没有业务读缓存，组件作为母版标准件提供，接入时必须显式评估一致性；
//   - 缓存永远不是权威数据源；任何「缓存与 DB 双写」都必须以 DB 提交成功为准。
package cache

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// NullPlaceholder 是空值缓存哨兵：查询结果为空时写入短 TTL 的该值，
// 避免不存在的 key 每次都穿透到 DB（缓存穿透）。
const NullPlaceholder = "__aggrelay_null__"

// IsNullPlaceholder 判断取到的值是否为空值占位。
func IsNullPlaceholder(value string) bool { return value == NullPlaceholder }

// ErrInvalidationFailed 表示至少一个缓存 key 删除失败。
var ErrInvalidationFailed = errors.New("缓存失效失败")

// JitteredTTL 给基础 TTL 叠加 ±jitter 比例的随机抖动，避免同一批 key 集中过期
// 引发缓存雪崩。rnd 返回 [0,1) 的随机数，便于测试注入；为 nil 时使用时间派生的默认源。
// jitter 被裁剪到 [0,1]；返回值恒为正且至少 1 毫秒。
func JitteredTTL(base time.Duration, jitter float64, rnd func() float64) time.Duration {
	if base <= 0 {
		return time.Millisecond
	}
	if jitter < 0 {
		jitter = 0
	}
	if jitter > 1 {
		jitter = 1
	}
	if rnd == nil {
		rnd = defaultRandom
	}
	factor := 1 + (2*rnd()-1)*jitter
	result := time.Duration(math.Round(float64(base) * factor))
	if result < time.Millisecond {
		return time.Millisecond
	}
	return result
}

var defaultRandomMu sync.Mutex
var defaultRandomState uint64 = uint64(time.Now().UnixNano()) | 1

// defaultRandom 是无外部依赖的 xorshift 伪随机源，仅用于 TTL 抖动，不用于安全场景。
func defaultRandom() float64 {
	defaultRandomMu.Lock()
	defer defaultRandomMu.Unlock()
	x := defaultRandomState
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	defaultRandomState = x
	return float64(x%1_000_000) / 1_000_000
}

type inflight struct {
	wg  sync.WaitGroup
	val any
	err error
}

// Group 是进程内 singleflight：同一 key 的并发回源只执行一次，防止热点 key
// 失效瞬间大量请求同时打到 DB（缓存击穿）。不同 key 互不阻塞；
// 回源结束后条目立即移除，因此错误不会被永久缓存。
type Group struct {
	mu    sync.Mutex
	calls map[string]*inflight
}

// Do 执行 fn 或复用同 key 正在进行的回源结果。fn 内不得再调用同一 Group 的相同 key。
func (g *Group) Do(key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if g.calls == nil {
		g.calls = make(map[string]*inflight)
	}
	if c, ok := g.calls[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err
	}
	c := &inflight{}
	c.wg.Add(1)
	g.calls[key] = c
	g.mu.Unlock()

	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				c.err = fmt.Errorf("回源 panic: %v", recovered)
			}
			// 先从表中摘除，再唤醒等待者：避免新请求在窗口期内复用已完成的旧结果。
			g.mu.Lock()
			delete(g.calls, key)
			g.mu.Unlock()
			c.wg.Done()
		}()
		c.val, c.err = fn()
	}()
	return c.val, c.err
}

// InvalidationRecorder 记录删除失败的 key，供异步重试 / 告警消费。
// 删除失败必须可观测：静默吞掉会让 DB 与缓存长期不一致。
type InvalidationRecorder interface {
	RecordFailure(key string, err error)
}

// InvalidateAfterCommit 在数据库事务**提交成功后**删除缓存（Cache-Aside 的正确顺序）。
// 禁止「先删缓存后提交事务」之外的裸并发双写；删除失败返回 ErrInvalidationFailed，
// 由调用方触发重试或延迟双删兜底。所有 key 都会被尝试，不会因首个失败而跳过其余 key。
//
// 延迟双删只能降低「读请求在写事务前后回填旧值」的概率，**不能保证一致性**，
// 更不是不使用事务/版本号的理由；需要强一致时应走主库读或版本号校验。
func InvalidateAfterCommit(deleter func(key string) error, keys []string, recorder InvalidationRecorder) error {
	if deleter == nil {
		return fmt.Errorf("%w: deleter 不能为空", ErrInvalidationFailed)
	}
	failed := false
	for _, key := range keys {
		if err := deleter(key); err != nil {
			failed = true
			if recorder != nil {
				recorder.RecordFailure(key, err)
			}
		}
	}
	if failed {
		return ErrInvalidationFailed
	}
	return nil
}
