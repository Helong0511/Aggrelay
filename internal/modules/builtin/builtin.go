// Package builtin 将现有母版能力登记为标准模块身份。
//
// 路由与 Handler 仍由 internal/app 兼容装配；本包负责：
//   - 编译期模块清单
//   - 按 profile.Features 推导运行时启用集
//   - 依赖闭合校验
package builtin

import (
	"fmt"

	"aggrelay/internal/modules/telegram"
	"aggrelay/internal/platform/module"
	"aggrelay/internal/profile"
)

// 模块编码常量，供 API、审计与后续授权复用。
const (
	CodeUserCore      = "user.core"
	CodeTenantCore    = "tenant.core"
	CodeAuthzCore     = "authz.core"
	CodeAuditCore     = "audit.core"
	CodeSystemConfig  = "system.config"
	CodeScheduler     = "system.scheduler"
	CodeOpenAPI       = "system.openapi"
	CodeRegistration  = "registration.core"
	CodeFileCenter    = "file.center"
	CodeFileChunked   = "file.chunked"
	CodeTaskCenter    = "task.center"
	CodeEventCenter   = "event.center"
	CodeWebhookCenter = "webhook.center"
	CodeNotifyCenter  = "notify.center"
	CodeTelegram      = "notify.telegram"
)

// Catalog 返回母版内置模块的完整元数据（含未启用项）。
func Catalog() []module.Meta {
	return []module.Meta{
		{Code: CodeUserCore, Name: "用户中心", Version: "1.0.0", Description: "用户、登录会话与主体扩展"},
		{Code: CodeTenantCore, Name: "租户中心", Version: "1.0.0", Description: "多租户隔离基础"},
		{Code: CodeAuthzCore, Name: "授权中心", Version: "1.0.0", Dependencies: []string{CodeUserCore, CodeTenantCore}, Description: "RBAC / Casbin 操作权限"},
		{Code: CodeAuditCore, Name: "审计中心", Version: "1.0.0", Dependencies: []string{CodeUserCore}, Description: "审计日志与安全事件"},
		{Code: CodeSystemConfig, Name: "系统设置", Version: "1.0.0", Dependencies: []string{CodeUserCore}, Description: "租户普通系统配置"},
		{Code: CodeScheduler, Name: "定时任务", Version: "1.0.0", Dependencies: []string{CodeUserCore}, Description: "统一 Cron 调度"},
		{Code: CodeOpenAPI, Name: "开放 API", Version: "1.0.0", Dependencies: []string{CodeUserCore}, Description: "临时/可配置 API 接入"},
		{Code: CodeRegistration, Name: "注册审批", Version: "1.0.0", FeatureKey: "registration", Dependencies: []string{CodeUserCore}, Description: "开放注册与审批"},
		{Code: CodeFileCenter, Name: "文件中心", Version: "1.0.0", FeatureKey: "files", Dependencies: []string{CodeUserCore}, Description: "文件上传下载与元数据"},
		{Code: CodeFileChunked, Name: "分片上传", Version: "1.0.0", FeatureKey: "chunkedUpload", Dependencies: []string{CodeFileCenter}, Description: "大文件分片与断点续传"},
		{Code: CodeTaskCenter, Name: "任务中心", Version: "1.0.0", FeatureKey: "tasks", Dependencies: []string{CodeUserCore}, Description: "任务派发与回执"},
		{Code: CodeEventCenter, Name: "事件中心", Version: "1.0.0", FeatureKey: "events", Dependencies: []string{CodeUserCore}, Description: "Outbox 事件"},
		{Code: CodeWebhookCenter, Name: "Webhook", Version: "1.0.0", FeatureKey: "webhooks", Dependencies: []string{CodeEventCenter}, Description: "外部回调接入"},
		{Code: CodeNotifyCenter, Name: "通知中心", Version: "1.0.0", FeatureKey: "notifications", Dependencies: []string{CodeEventCenter}, Description: "站内通知"},
		{Code: CodeTelegram, Name: "Telegram 通知", Version: "1.0.0", Dependencies: []string{CodeUserCore}, Description: "操作通知推送到 Telegram"},
	}
}

// NewRegistry 注册全部内置模块；对系统设置/调度/开放 API 使用可贡献实现。
func NewRegistry() (*module.Registry, error) {
	reg := module.NewRegistry()
	special := map[string]module.Module{
		CodeSystemConfig: systemConfigModule(),
		CodeScheduler:    systemSchedulerModule(),
		CodeOpenAPI:      systemOpenAPIModule(),
		CodeTelegram:     telegram.Module(),
	}
	for _, meta := range Catalog() {
		if m, ok := special[meta.Code]; ok {
			if err := reg.Register(m); err != nil {
				return nil, err
			}
			continue
		}
		if err := reg.Register(module.Static{M: meta}); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// EnabledCodes 按功能开关推导运行时启用模块（核心模块始终启用）。
func EnabledCodes(features profile.Features) []string {
	enabled := []string{CodeUserCore, CodeTenantCore, CodeAuthzCore, CodeAuditCore, CodeSystemConfig, CodeScheduler, CodeOpenAPI, CodeTelegram}
	add := func(on bool, code string) {
		if on {
			enabled = append(enabled, code)
		}
	}
	add(features.Registration, CodeRegistration)
	add(features.Files, CodeFileCenter)
	add(features.ChunkedUpload, CodeFileChunked)
	add(features.Tasks, CodeTaskCenter)
	add(features.Events, CodeEventCenter)
	add(features.Webhooks, CodeWebhookCenter)
	add(features.Notifications, CodeNotifyCenter)
	return enabled
}

// Build 创建注册表并校验当前功能集对应的启用模块依赖。
func Build(features profile.Features) (*module.Registry, []string, error) {
	reg, err := NewRegistry()
	if err != nil {
		return nil, nil, err
	}
	enabled := EnabledCodes(features)
	if err := reg.ValidateEnabled(enabled); err != nil {
		return nil, nil, fmt.Errorf("内置模块启用集非法: %w", err)
	}
	return reg, enabled, nil
}

// Status 描述模块在当前进程的编译与启用状态。
type Status struct {
	module.Meta
	Compiled       bool `json:"compiled"`
	RuntimeEnabled bool `json:"runtime_enabled"`
}

// Contributions 汇总当前启用模块的权限/菜单/任务贡献（只读）。
type Contributions struct {
	Permissions []module.PermissionSpec `json:"permissions"`
	Menus       []module.MenuSpec       `json:"menus"`
	Tasks       []module.TaskSpec       `json:"tasks"`
}

// StatusList 返回全部内置模块及其启用状态。
func StatusList(features profile.Features) ([]Status, error) {
	reg, enabled, err := Build(features)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(enabled))
	for _, code := range enabled {
		set[code] = struct{}{}
	}
	metas := reg.List()
	out := make([]Status, 0, len(metas))
	for _, meta := range metas {
		_, on := set[meta.Code]
		out = append(out, Status{Meta: meta, Compiled: true, RuntimeEnabled: on})
	}
	return out, nil
}

// CollectContributions 返回启用集上的模块贡献汇总。
func CollectContributions(features profile.Features) (*Contributions, error) {
	reg, enabled, err := Build(features)
	if err != nil {
		return nil, err
	}
	return &Contributions{
		Permissions: reg.CollectPermissions(enabled),
		Menus:       reg.CollectMenus(enabled),
		Tasks:       reg.CollectTasks(enabled),
	}, nil
}
