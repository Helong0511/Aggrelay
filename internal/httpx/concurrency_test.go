package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimitConcurrencyRejectsWhenFull(t *testing.T) {
	limit := LimitConcurrency(1)
	entered := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	handler := limit(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	})

	go func() {
		defer close(finished)
		handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("首个请求未进入处理器")
	}

	// 超限请求必须立即返回，不能排队等待首个请求释放。
	rejected := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		rejected <- rec
	}()

	select {
	case rec := <-rejected:
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("并发额度耗尽应返回 503，实际 %d", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "1" {
			t.Fatalf("Retry-After 期望 1，实际 %q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control 期望 no-store，实际 %q", got)
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
			t.Fatalf("Content-Type 不匹配: %q", got)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("503 响应应为合法 JSON: %v", err)
		}
		if body["code"] != "server_busy" {
			t.Fatalf("错误码期望 server_busy，实际 %q", body["code"])
		}
		if body["message"] == "" {
			t.Fatal("错误消息不能为空")
		}
	case <-time.After(time.Second):
		t.Fatal("超限请求不应阻塞等待")
	}

	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("首个请求未正常结束")
	}
}

func TestLimitConcurrencyReleasesSlot(t *testing.T) {
	limit := LimitConcurrency(1)
	release := make(chan struct{})
	started := make(chan struct{})
	var entered atomic.Int32
	handler := limit(func(w http.ResponseWriter, _ *http.Request) {
		if entered.Add(1) == 1 {
			close(started)
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	})

	finished := make(chan struct{})
	go func() {
		defer close(finished)
		handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("首个请求未进入处理器")
	}

	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("额度未释放前应拒绝新请求，实际 %d", rec.Code)
	}

	close(release)
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("首个请求未正常结束")
	}

	rec = httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("额度释放后应放行，实际 %d", rec.Code)
	}
}

func TestLimitConcurrencyReleasesAfterPanic(t *testing.T) {
	limit := LimitConcurrency(1)
	panicking := limit(func(http.ResponseWriter, *http.Request) {
		panic("handler panic")
	})
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("处理器 panic 应向上传播")
			}
		}()
		panicking(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}()

	rec := httptest.NewRecorder()
	limit(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("panic 后额度应释放，实际 %d", rec.Code)
	}
}

func TestLimitConcurrencyBoundsActiveHandlers(t *testing.T) {
	const (
		limitValue = 4
		requests   = 32
	)
	limit := LimitConcurrency(limitValue)
	var active atomic.Int32
	var peak atomic.Int32
	var succeeded atomic.Int32
	handler := limit(func(w http.ResponseWriter, _ *http.Request) {
		current := active.Add(1)
		defer active.Add(-1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		succeeded.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})

	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusNoContent && rec.Code != http.StatusServiceUnavailable {
				t.Errorf("意外状态码: %d", rec.Code)
			}
		}()
	}
	wg.Wait()

	if peak.Load() > limitValue {
		t.Fatalf("同时执行的请求数超过上限: %d", peak.Load())
	}
	if succeeded.Load() == 0 {
		t.Fatal("至少应有请求成功执行")
	}
}
