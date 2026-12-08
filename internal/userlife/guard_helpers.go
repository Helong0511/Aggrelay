package userlife

import (
	"context"
	"fmt"
)

// CompositeCloseGuard 按顺序执行多个注销守卫；任一阻断即汇总全部阻断项后返回。
type CompositeCloseGuard struct {
	name   string
	guards []CloseGuard
}

// NewCompositeCloseGuard 组合多个守卫，便于派生模块一次性注册。
func NewCompositeCloseGuard(name string, guards ...CloseGuard) *CompositeCloseGuard {
	out := make([]CloseGuard, 0, len(guards))
	for _, guard := range guards {
		if guard != nil {
			out = append(out, guard)
		}
	}
	if name == "" {
		name = "composite"
	}
	return &CompositeCloseGuard{name: name, guards: out}
}

func (g *CompositeCloseGuard) Name() string { return g.name }

func (g *CompositeCloseGuard) Check(ctx context.Context, tenantID, userID string) (CloseBlockers, error) {
	if g == nil {
		return CloseBlockers{}, fmt.Errorf("组合注销守卫未配置")
	}
	items := make([]CloseBlockerItem, 0)
	for _, guard := range g.guards {
		result, err := guard.Check(ctx, tenantID, userID)
		if err != nil {
			return CloseBlockers{}, fmt.Errorf("注销守卫 %s 失败: %w", guard.Name(), err)
		}
		if result.Blocking {
			items = append(items, result.Items...)
		}
	}
	if len(items) == 0 {
		return CloseBlockers{}, nil
	}
	return CloseBlockers{Blocking: true, Items: items}, nil
}

// FuncCloseGuard 把函数适配为 CloseGuard，便于派生平台快速挂接。
type FuncCloseGuard struct {
	GuardName string
	Fn        func(ctx context.Context, tenantID, userID string) (CloseBlockers, error)
}

func (g FuncCloseGuard) Name() string {
	if g.GuardName == "" {
		return "func_guard"
	}
	return g.GuardName
}

func (g FuncCloseGuard) Check(ctx context.Context, tenantID, userID string) (CloseBlockers, error) {
	if g.Fn == nil {
		return CloseBlockers{}, nil
	}
	return g.Fn(ctx, tenantID, userID)
}
