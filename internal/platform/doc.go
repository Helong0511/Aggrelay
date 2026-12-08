// Package platform 是母版平台化能力的根命名空间。
//
// 目录约定（清晰分层，禁止与业务域混放）：
//
//	internal/platform/module      模块元数据、注册、依赖校验
//	internal/platform/release     生产版本（模块组合）清单
//	internal/platform/entitlement 租户模块授权
//	internal/platform/access      统一访问控制链（模块/授权/角色/数据范围）
//
// 业务与可裁剪能力的具体实现注册在：
//
//	internal/modules/builtin      将现有核心能力登记为标准模块
//	internal/modules/<code>/      未来独立业务模块（如 ad.cpl）
//
// 与 internal/profile.Features 的关系：
//
//	Profile/Features = 进程内编译与运行时裁剪（硬件档位）
//	Module/Release/Entitlement = 业务可组合与租户授权（平台化）
//	二者双轨并存，Features 不能冒充租户模块授权。
package platform
