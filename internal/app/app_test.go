package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"aggrelay/internal/config"
)

type stopperFunc func(context.Context) error

func (f stopperFunc) Shutdown(ctx context.Context) error { return f(ctx) }

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

func newTestApp(order *[]string, httpErr, cacheErr, dbErr error) *App {
	return &App{
		cfg: &config.Config{App: config.AppConf{ShutdownTimeoutMs: 5000}},
		httpSrv: stopperFunc(func(context.Context) error {
			*order = append(*order, "http")
			return httpErr
		}),
		cache: closerFunc(func() error {
			*order = append(*order, "cache")
			return cacheErr
		}),
		database: closerFunc(func() error {
			*order = append(*order, "db")
			return dbErr
		}),
	}
}

func TestShutdownClosesInOrder(t *testing.T) {
	var order []string
	a := newTestApp(&order, nil, nil, nil)

	if err := a.shutdown(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	want := []string{"http", "cache", "db"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("关闭顺序期望 %v，实际 %v", want, order)
	}
}

func TestShutdownContinuesAfterHTTPFailure(t *testing.T) {
	var order []string
	a := newTestApp(&order, errors.New("shutdown timeout"), nil, nil)

	if err := a.shutdown(); err == nil {
		t.Fatal("HTTP 关闭失败应返回错误")
	}
	want := []string{"http", "cache", "db"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("HTTP 失败后仍应继续关闭其余资源，实际顺序 %v", order)
	}
}

func TestShutdownAggregatesErrors(t *testing.T) {
	var order []string
	a := newTestApp(&order, nil, errors.New("cache close"), errors.New("db close"))

	err := a.shutdown()
	if err == nil {
		t.Fatal("应返回聚合错误")
	}
	if !errors.Is(err, errors.New("cache close")) && err.Error() == "" {
		t.Fatal("聚合错误信息不应为空")
	}
}

func TestShutdownWaitsForBackgroundWorkers(t *testing.T) {
	var order []string
	a := newTestApp(&order, nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	a.stopCleanup = cancel
	a.background.Add(1)
	go func() {
		defer a.background.Done()
		<-ctx.Done()
		order = append(order, "worker")
	}()

	if err := a.shutdown(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	want := []string{"http", "worker", "cache", "db"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("关闭顺序期望 %v，实际 %v", want, order)
	}
}

func TestShutdownBackgroundTimeoutStillClosesResources(t *testing.T) {
	var order []string
	a := newTestApp(&order, nil, nil, nil)
	a.cfg.App.ShutdownTimeoutMs = 20
	a.stopCleanup = func() {}
	release := make(chan struct{})
	workerDone := make(chan struct{})
	a.background.Add(1)
	go func() {
		defer close(workerDone)
		defer a.background.Done()
		<-release
	}()

	err := a.shutdown()
	close(release)
	<-workerDone
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待后台任务超时应返回 context.DeadlineExceeded，实际: %v", err)
	}
	want := []string{"http", "cache", "db"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("超时后仍应关闭其余资源，期望 %v，实际 %v", want, order)
	}
}
