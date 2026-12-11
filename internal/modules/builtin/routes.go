package builtin

import "aggrelay/internal/platform/module"

// RouteBindings 返回扩展能力 API 前缀与模块编码的映射（核心路由不登记）。
func RouteBindings() []module.RouteBinding {
	return []module.RouteBinding{
		{ModuleCode: CodeFileChunked, PathPrefix: "/api/v1/files/uploads"},
		{ModuleCode: CodeFileCenter, PathPrefix: "/api/v1/files"},
		{ModuleCode: CodeTaskCenter, PathPrefix: "/api/v1/tasks"},
		{ModuleCode: CodeEventCenter, PathPrefix: "/api/v1/events"},
		{ModuleCode: CodeWebhookCenter, PathPrefix: "/api/v1/webhooks"},
		{ModuleCode: CodeNotifyCenter, PathPrefix: "/api/v1/notifications"},
		{ModuleCode: CodeRegistration, PathPrefix: "/api/v1/registrations"},
		{ModuleCode: CodeOpenAPI, PathPrefix: "/api/v1/open-api"},
		{ModuleCode: CodeOpenAPI, PathPrefix: "/api/v1/open"},
		{ModuleCode: CodeTelegram, PathPrefix: "/api/v1/telegram"},
	}
}
