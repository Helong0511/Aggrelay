// Package coreversion 提供母版核心版本常量，供健康页、开放 API 与升级检查复用。
package coreversion

const (
	// Product 是对外产品名。
	Product = "Go Universal Admin"
	// Core 是母版核心语义化版本。
	Core = "2.0.0"
	// Codename 便于发行说明引用，可与仓库名不同。
	Codename = "aggrelay"
)

// Info 返回可公开的版本摘要。
func Info() map[string]string {
	return map[string]string{
		"product":      Product,
		"core_version": Core,
		"codename":     Codename,
	}
}
