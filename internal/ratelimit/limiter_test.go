package ratelimit

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func newTestLimiter(t *testing.T, rate float64, burst, maxKeys int) (*Limiter, *time.Time) {
	t.Helper()
	l, err := New(rate, burst, maxKeys)
	if err != nil {
		t.Fatalf("构造限流器失败: %v", err)
	}
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	return l, &now
}

func TestAllowConsumesBurstThenRejects(t *testing.T) {
	l, _ := newTestLimiter(t, 1, 2, 10)

	if !l.Allow("client") {
		t.Fatal("首次请求应放行")
	}
	if !l.Allow("client") {
		t.Fatal("第二个请求应放行")
	}
	if l.Allow("client") {
		t.Fatal("耗尽突发额度后应拒绝")
	}
}

func TestAllowRefillsOverTime(t *testing.T) {
	l, now := newTestLimiter(t, 1, 1, 10)

	if !l.Allow("client") {
		t.Fatal("首次请求应放行")
	}
	if l.Allow("client") {
		t.Fatal("额度耗尽后应拒绝")
	}

	*now = now.Add(time.Second)
	if !l.Allow("client") {
		t.Fatal("补充一个令牌后应放行")
	}
}

func TestAllowDoesNotExceedBurstAfterIdle(t *testing.T) {
	l, now := newTestLimiter(t, 1, 2, 10)

	*now = now.Add(time.Hour)
	if !l.Allow("client") {
		t.Fatal("首次请求应放行")
	}
	if !l.Allow("client") {
		t.Fatal("第二个请求应放行")
	}
	if l.Allow("client") {
		t.Fatal("空闲再久也不得超过突发上限")
	}
}

func TestKeysAreIsolated(t *testing.T) {
	l, _ := newTestLimiter(t, 1, 1, 10)

	if !l.Allow("a") {
		t.Fatal("a 首次请求应放行")
	}
	if !l.Allow("b") {
		t.Fatal("b 不应受 a 的额度影响")
	}
	if l.Allow("a") {
		t.Fatal("a 额度耗尽后应拒绝")
	}
}

func TestMaxKeysRejectsNewKeyWhenFull(t *testing.T) {
	l, now := newTestLimiter(t, 0.1, 1, 1)

	if !l.Allow("a") {
		t.Fatal("a 首次请求应放行")
	}
	if l.Allow("b") {
		t.Fatal("key 达到上限且无满桶可回收时应拒绝新 key")
	}
	if l.Len() != 1 {
		t.Fatalf("桶数量应保持 1，实际 %d", l.Len())
	}

	*now = now.Add(time.Hour)
	if !l.Allow("b") {
		t.Fatal("a 的桶回满被清理后应允许新 key")
	}
}

func TestSweepRemovesFullBuckets(t *testing.T) {
	l, now := newTestLimiter(t, 1, 1, 10)

	if !l.Allow("a") {
		t.Fatal("a 首次请求应放行")
	}
	*now = now.Add(2 * time.Minute)
	if !l.Allow("b") {
		t.Fatal("b 首次请求应放行")
	}
	if l.Len() != 1 {
		t.Fatalf("已回满的桶应被清理，实际桶数量 %d", l.Len())
	}
}

func TestAllowRejectsEmptyKey(t *testing.T) {
	l, _ := newTestLimiter(t, 1, 1, 10)
	if l.Allow("") {
		t.Fatal("空 key 应拒绝")
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name    string
		rate    float64
		burst   int
		maxKeys int
	}{
		{name: "零速率", rate: 0, burst: 1, maxKeys: 1},
		{name: "负速率", rate: -1, burst: 1, maxKeys: 1},
		{name: "零突发", rate: 1, burst: 0, maxKeys: 1},
		{name: "零 key 上限", rate: 1, burst: 1, maxKeys: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.rate, tc.burst, tc.maxKeys); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("期望 ErrInvalidConfig，实际 %v", err)
			}
		})
	}
}

func TestAllowIsConcurrencySafe(t *testing.T) {
	l, _ := newTestLimiter(t, 1000, 10, 100)

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.Allow("client")
		}()
	}
	wg.Wait()

	if l.Len() != 1 {
		t.Fatalf("同一 key 应只有一个桶，实际 %d", l.Len())
	}
}
