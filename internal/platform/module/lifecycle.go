package module

import (
	"context"
	"fmt"
	"sort"
)

// LifecycleOrder 按依赖拓扑返回启用模块（依赖在前）。enabled 为空表示全部已注册模块。
func (r *Registry) LifecycleOrder(enabled []string) ([]Module, error) {
	mods := r.modules(enabled)
	if len(mods) == 0 {
		return nil, nil
	}
	set := make(map[string]struct{}, len(mods))
	byCode := make(map[string]Module, len(mods))
	for _, m := range mods {
		code := m.Meta().Code
		set[code] = struct{}{}
		byCode[code] = m
	}

	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]int, len(set))
	order := make([]Module, 0, len(mods))
	var visit func(string) error
	visit = func(code string) error {
		switch color[code] {
		case gray:
			return fmt.Errorf("模块依赖成环: %s", code)
		case black:
			return nil
		}
		color[code] = gray
		for _, dep := range byCode[code].Meta().Dependencies {
			if _, ok := set[dep]; !ok {
				continue
			}
			if err := visit(dep); err != nil {
				return err
			}
		}
		color[code] = black
		order = append(order, byCode[code])
		return nil
	}
	codes := make([]string, 0, len(set))
	for code := range set {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		if err := visit(code); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// RunInitialize 按依赖顺序调用实现了 Lifecycle 的模块。
func (r *Registry) RunInitialize(ctx context.Context, enabled []string) error {
	return r.runLifecycle(ctx, enabled, false, func(l Lifecycle, c context.Context) error {
		return l.Initialize(c)
	})
}

// RunStart 按依赖顺序启动模块。
func (r *Registry) RunStart(ctx context.Context, enabled []string) error {
	return r.runLifecycle(ctx, enabled, false, func(l Lifecycle, c context.Context) error {
		return l.Start(c)
	})
}

// RunStop 按依赖逆序停止模块；单个失败不阻断其余，最后汇总错误。
func (r *Registry) RunStop(ctx context.Context, enabled []string) error {
	return r.runLifecycle(ctx, enabled, true, func(l Lifecycle, c context.Context) error {
		return l.Stop(c)
	})
}

func (r *Registry) runLifecycle(
	ctx context.Context,
	enabled []string,
	reverse bool,
	call func(Lifecycle, context.Context) error,
) error {
	order, err := r.LifecycleOrder(enabled)
	if err != nil {
		return err
	}
	if reverse {
		for i, j := 0, len(order)-1; i < j; i, j = i+1, j-1 {
			order[i], order[j] = order[j], order[i]
		}
	}
	var errs []error
	for _, m := range order {
		lc, ok := m.(Lifecycle)
		if !ok {
			continue
		}
		if err := call(lc, ctx); err != nil {
			wrapped := fmt.Errorf("模块 %s: %w", m.Meta().Code, err)
			if reverse {
				errs = append(errs, wrapped)
				continue
			}
			return wrapped
		}
	}
	if len(errs) == 0 {
		return nil
	}
	msg := "模块停止失败"
	for _, e := range errs {
		msg += "; " + e.Error()
	}
	return fmt.Errorf("%s", msg)
}

// Hooks 用可选回调实现 Lifecycle，便于 builtin 模块挂接启停逻辑。
type Hooks struct {
	M       Meta
	OnInit  func(ctx context.Context) error
	OnStart func(ctx context.Context) error
	OnStop  func(ctx context.Context) error
}

// Meta 返回钩子模块元数据。
func (h Hooks) Meta() Meta { return h.M }

// Initialize 调用 OnInit（可空）。
func (h Hooks) Initialize(ctx context.Context) error {
	if h.OnInit == nil {
		return nil
	}
	return h.OnInit(ctx)
}

// Start 调用 OnStart（可空）。
func (h Hooks) Start(ctx context.Context) error {
	if h.OnStart == nil {
		return nil
	}
	return h.OnStart(ctx)
}

// Stop 调用 OnStop（可空）。
func (h Hooks) Stop(ctx context.Context) error {
	if h.OnStop == nil {
		return nil
	}
	return h.OnStop(ctx)
}
