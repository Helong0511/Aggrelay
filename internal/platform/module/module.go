// Package module 提供编译期模块注册、元数据与依赖校验。
//
// 模块是否编译进进程，与某个租户是否有权使用该模块，是两个独立概念。
// 本包只负责前者（注册与依赖）；租户授权见 platform/entitlement。
package module

import "fmt"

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

// Module 是编译期模块契约；当前阶段以元数据为主，路由仍由 app 兼容装配。
type Module interface {
	Meta() Meta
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
