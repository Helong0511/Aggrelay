// Package module 提供编译期模块注册、元数据与依赖校验。
//
// 模块是否编译进进程，与某个租户是否有权使用该模块，是两个独立概念。
// 本包只负责前者（注册与依赖）；租户授权见 platform/entitlement。
//
// V2.0：在 Meta 之外提供可选接口（Routes / Permissions / Menus / Tasks / Lifecycle），
// 模块按需实现，避免强制空方法；路由装配仍可由 app 兼容层调用。
package module

import (
	"context"
	"fmt"
)

// Meta 描述一个可注册业务/能力模块的不变元数据。
type Meta struct {
	// Code 唯一模块编码，例如 user.core、file.center。
	Code string `json:"code"`
	// Name 人类可读名称。
	Name string `json:"name"`
	// Version 模块语义化版本。
	Version string `json:"version"`
	// Dependencies 依赖的其它模块编码；启动时做存在性与环检测。
	Dependencies []string `json:"dependencies,omitempty"`
	// FeatureKey 对应 profile.Features 的字段名（小写 JSON 风格），
	// 空字符串表示核心模块，始终视为已编译启用。
	FeatureKey string `json:"feature_key,omitempty"`
	// Description 简要说明。
	Description string `json:"description,omitempty"`
}

// Module 是编译期模块契约；至少提供元数据。
type Module interface {
	Meta() Meta
}

// PermissionSpec 描述模块贡献的权限点（与 path+method 对齐，可附带语义码）。
type PermissionSpec struct {
	Object string
	Action string
	Code   string
	Label  string
}

// MenuSpec 描述模块贡献的前端菜单键（具体渲染由 Web 导航表或后续动态菜单消费）。
type MenuSpec struct {
	Path       string
	LabelKey   string
	Permission string // 可选：object|action
}

// TaskSpec 描述模块贡献的定时任务（handler_key 必须已在进程内注册）。
type TaskSpec struct {
	JobKey     string
	Name       string
	CronExpr   string
	HandlerKey string
}

// PermissionRegistrar 可选：注册权限元数据。
type PermissionRegistrar interface {
	RegisterPermissions() []PermissionSpec
}

// MenuRegistrar 可选：注册菜单。
type MenuRegistrar interface {
	RegisterMenus() []MenuSpec
}

// TaskRegistrar 可选：注册定时任务定义。
type TaskRegistrar interface {
	RegisterTasks() []TaskSpec
}

// Lifecycle 可选：模块启停钩子。
type Lifecycle interface {
	Initialize(ctx context.Context) error
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
}

// Static 用纯元数据实现 Module，适合把现有能力包装成模块身份。
type Static struct {
	M Meta
}

// Meta 返回静态元数据。
func (s Static) Meta() Meta { return s.M }

// ValidateMeta 校验元数据必填项与自依赖。
func ValidateMeta(m Meta) error {
	if m.Code == "" {
		return fmt.Errorf("模块编码不能为空")
	}
	if m.Name == "" {
		return fmt.Errorf("模块 %s 名称不能为空", m.Code)
	}
	if m.Version == "" {
		return fmt.Errorf("模块 %s 版本不能为空", m.Code)
	}
	for _, dep := range m.Dependencies {
		if dep == "" {
			return fmt.Errorf("模块 %s 依赖编码不能为空", m.Code)
		}
		if dep == m.Code {
			return fmt.Errorf("模块 %s 不能依赖自身", m.Code)
		}
	}
	return nil
}
