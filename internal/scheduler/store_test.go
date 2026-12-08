package scheduler

import (
	"context"
	"testing"
)

func TestRegistryRejectsDuplicateAndShellLike(t *testing.T) {
	reg := NewRegistry()
	if err := reg.Register("system.echo", func(ctx context.Context, job Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register("system.echo", func(ctx context.Context, job Job) error { return nil }); err == nil {
		t.Fatal("重复注册应失败")
	}
	if err := reg.Register("Bad Key", func(ctx context.Context, job Job) error { return nil }); err == nil {
		t.Fatal("非法 handler key 应失败")
	}
}
