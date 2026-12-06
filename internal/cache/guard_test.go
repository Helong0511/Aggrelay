package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupCollapsesConcurrentMisses(t *testing.T) {
	var g Group
	var calls int32
	var wg sync.WaitGroup
	results := make([]any, 100)
	errs := make([]error, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = g.Do("hot-key", func() (any, error) {
				atomic.AddInt32(&calls, 1)
				time.Sleep(20 * time.Millisecond)
				return "db-value", nil
			})
		}(i)
	}
	wg.Wait()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("热点 key 并发回源必须只执行 1 次，实际 %d", got)
	}
	for i := range results {
		if errs[i] != nil || results[i] != "db-value" {
			t.Fatalf("第 %d 个调用结果异常: %v / %v", i, results[i], errs[i])
		}
	}
}

func TestGroupDifferentKeysDoNotBlockAndErrorsAreNotCached(t *testing.T) {
	var g Group
	v, err := g.Do("a", func() (any, error) { return "A", nil })
	if err != nil || v != "A" {
		t.Fatalf("不同 key 应独立回源: %v / %v", v, err)
	}
	v, err = g.Do("b", func() (any, error) { return "B", nil })
	if err != nil || v != "B" {
		t.Fatalf("不同 key 应独立回源: %v / %v", v, err)
	}

	sentinel := errors.New("db down")
	if _, err := g.Do("retry", func() (any, error) { return nil, sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("回源错误必须传递，实际 %v", err)
	}
	v, err = g.Do("retry", func() (any, error) { return "recovered", nil })
	if err != nil || v != "recovered" {
		t.Fatalf("错误不得被缓存，重试必须重新回源: %v / %v", v, err)
	}
}

func TestGroupRecoversFromPanic(t *testing.T) {
	var g Group
	_, err := g.Do("panic", func() (any, error) { panic("boom") })
	if err == nil {
		t.Fatal("回源 panic 必须转换为错误，不得阻塞后续调用")
	}
	if _, err := g.Do("panic", func() (any, error) { return "ok", nil }); err != nil {
		t.Fatalf("panic 后同 key 必须可重新回源: %v", err)
	}
}

func TestJitteredTTLRangeAndBounds(t *testing.T) {
	base := 10 * time.Minute
	cases := []struct {
		name   string
		rnd    func() float64
		jitter float64
		want   time.Duration
	}{
		{"下限", func() float64 { return 0 }, 0.2, 8 * time.Minute},
		{"中值", func() float64 { return 0.5 }, 0.2, 10 * time.Minute},
		{"上限", func() float64 { return 0.999999 }, 0.2, 12 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := JitteredTTL(base, tc.jitter, tc.rnd)
			if got < tc.want-time.Second || got > tc.want+time.Second {
				t.Fatalf("抖动 TTL 越界: got=%v want≈%v", got, tc.want)
			}
		})
	}
	if JitteredTTL(0, 1, func() float64 { return 0 }) < time.Millisecond {
		t.Fatal("非正 base 必须退化为最小正 TTL")
	}
	if got := JitteredTTL(base, 5, func() float64 { return 0 }); got < time.Millisecond {
		t.Fatalf("超大 jitter 裁剪后仍必须返回正 TTL，实际 %v", got)
	}
}

func TestNullPlaceholder(t *testing.T) {
	if !IsNullPlaceholder(NullPlaceholder) || IsNullPlaceholder("real-value") || IsNullPlaceholder("") {
		t.Fatal("空值占位识别异常")
	}
}

type recordingInvalidator struct {
	mu   sync.Mutex
	keys []string
}

func (r *recordingInvalidator) RecordFailure(key string, _ error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keys = append(r.keys, key)
}

func TestInvalidateAfterCommitReportsEveryFailure(t *testing.T) {
	recorder := &recordingInvalidator{}
	attempted := 0
	err := InvalidateAfterCommit(func(key string) error {
		attempted++
		if key == "b" {
			return errors.New("redis unavailable")
		}
		return nil
	}, []string{"a", "b", "c"}, recorder)
	if !errors.Is(err, ErrInvalidationFailed) {
		t.Fatalf("删除失败必须返回可判定错误，实际 %v", err)
	}
	if attempted != 3 {
		t.Fatalf("首个失败不得跳过其余 key，实际尝试 %d 个", attempted)
	}
	if len(recorder.keys) != 1 || recorder.keys[0] != "b" {
		t.Fatalf("失败 key 必须可观测，实际 %v", recorder.keys)
	}
	if err := InvalidateAfterCommit(func(string) error { return nil }, []string{"a"}, nil); err != nil {
		t.Fatalf("全部成功不应返回错误: %v", err)
	}
	if err := InvalidateAfterCommit(nil, []string{"a"}, nil); !errors.Is(err, ErrInvalidationFailed) {
		t.Fatal("空 deleter 必须 fail-fast")
	}
}
