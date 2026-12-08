// Package modules 存放可组合业务/能力模块的实现与注册入口。
//
// 目录约定：
//
//	internal/modules/builtin   将母版现有能力登记为标准模块（本阶段）
//	internal/modules/<code>/   未来独立业务模块源码根，例如 ad.cpl、finance.settlement
//
// 模块元数据与注册表实现位于 internal/platform/module；
// 本目录只放「模块内容」与「向注册表登记」的代码，保持平台核与业务实现分离。
package modules
