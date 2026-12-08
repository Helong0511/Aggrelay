package module

import (
	"fmt"
	"sort"
	"strings"
)

// Registry 持有进程内已编译模块的注册表。
type Registry struct {
	byCode map[string]Module
}

// NewRegistry 创建空注册表。
func NewRegistry() *Registry {
	return &Registry{byCode: make(map[string]Module)}
}

// Register 注册模块；重复编码或非法元数据返回错误。
func (r *Registry) Register(m Module) error {
	if m == nil {
		return fmt.Errorf("模块不能为空")
	}
	meta := m.Meta()
	if err := ValidateMeta(meta); err != nil {
		return err
	}
	if _, exists := r.byCode[meta.Code]; exists {
		return fmt.Errorf("模块编码重复: %s", meta.Code)
	}
	r.byCode[meta.Code] = m
	return nil
}

// Get 按编码查找模块。
func (r *Registry) Get(code string) (Module, bool) {
	m, ok := r.byCode[code]
	return m, ok
}

// List 按编码排序返回全部元数据。
func (r *Registry) List() []Meta {
	out := make([]Meta, 0, len(r.byCode))
	for _, m := range r.byCode {
		out = append(out, m.Meta())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// Codes 返回已注册编码集合（排序）。
func (r *Registry) Codes() []string {
	out := make([]string, 0, len(r.byCode))
	for code := range r.byCode {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// CollectPermissions 汇总已启用（或全部已注册）模块贡献的权限点。
// enabled 为空时收集全部已注册模块。
func (r *Registry) CollectPermissions(enabled []string) []PermissionSpec {
	var out []PermissionSpec
	for _, m := range r.modules(enabled) {
		pr, ok := m.(PermissionRegistrar)
		if !ok {
			continue
		}
		out = append(out, pr.RegisterPermissions()...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Object == out[j].Object {
			return out[i].Action < out[j].Action
		}
		return out[i].Object < out[j].Object
	})
	return out
}

// CollectMenus 汇总模块菜单贡献。
func (r *Registry) CollectMenus(enabled []string) []MenuSpec {
	var out []MenuSpec
	for _, m := range r.modules(enabled) {
		mr, ok := m.(MenuRegistrar)
		if !ok {
			continue
		}
		out = append(out, mr.RegisterMenus()...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// CollectTasks 汇总模块定时任务贡献。
func (r *Registry) CollectTasks(enabled []string) []TaskSpec {
	var out []TaskSpec
	for _, m := range r.modules(enabled) {
		tr, ok := m.(TaskRegistrar)
		if !ok {
			continue
		}
		out = append(out, tr.RegisterTasks()...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].JobKey < out[j].JobKey })
	return out
}

func (r *Registry) modules(enabled []string) []Module {
	if len(enabled) == 0 {
		codes := r.Codes()
		out := make([]Module, 0, len(codes))
		for _, code := range codes {
			out = append(out, r.byCode[code])
		}
		return out
	}
	set := make(map[string]struct{}, len(enabled))
	for _, code := range enabled {
		set[strings.TrimSpace(code)] = struct{}{}
	}
	codes := make([]string, 0, len(set))
	for code := range set {
		if _, ok := r.byCode[code]; ok {
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	out := make([]Module, 0, len(codes))
	for _, code := range codes {
		out = append(out, r.byCode[code])
	}
	return out
}

// ValidateEnabled 校验启用集合：模块必须已注册、依赖闭合、无环。
func (r *Registry) ValidateEnabled(enabled []string) error {
	set := make(map[string]struct{}, len(enabled))
	for _, code := range enabled {
		code = strings.TrimSpace(code)
		if code == "" {
			return fmt.Errorf("启用模块编码不能为空")
		}
		if _, ok := r.byCode[code]; !ok {
			return fmt.Errorf("启用了未注册模块: %s", code)
		}
		set[code] = struct{}{}
	}
	for code := range set {
		meta := r.byCode[code].Meta()
		for _, dep := range meta.Dependencies {
			if _, ok := set[dep]; !ok {
				return fmt.Errorf("模块 %s 依赖 %s，但未启用", code, dep)
			}
		}
	}
	return detectCycle(r, set)
}

func detectCycle(r *Registry, enabled map[string]struct{}) error {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]int, len(enabled))
	var visit func(string, []string) error
	visit = func(code string, stack []string) error {
		switch color[code] {
		case gray:
			return fmt.Errorf("模块依赖成环: %s", strings.Join(append(stack, code), " -> "))
		case black:
			return nil
		}
		color[code] = gray
		for _, dep := range r.byCode[code].Meta().Dependencies {
			if _, ok := enabled[dep]; !ok {
				continue
			}
			if err := visit(dep, append(stack, code)); err != nil {
				return err
			}
		}
		color[code] = black
		return nil
	}
	codes := make([]string, 0, len(enabled))
	for code := range enabled {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		if err := visit(code, nil); err != nil {
			return err
		}
	}
	return nil
}
