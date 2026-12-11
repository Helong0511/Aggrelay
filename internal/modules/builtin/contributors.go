package builtin

import (
	"context"

	"aggrelay/internal/platform/module"
)

// contributing 在 Meta 之外贡献权限 / 菜单 / 任务定义，供装配与平台清单消费。
type contributing struct {
	meta        module.Meta
	permissions []module.PermissionSpec
	menus       []module.MenuSpec
	tasks       []module.TaskSpec
	onInit      func(ctx context.Context) error
	onStart     func(ctx context.Context) error
	onStop      func(ctx context.Context) error
}

func (c contributing) Meta() module.Meta { return c.meta }

func (c contributing) RegisterPermissions() []module.PermissionSpec {
	return append([]module.PermissionSpec(nil), c.permissions...)
}

func (c contributing) RegisterMenus() []module.MenuSpec {
	return append([]module.MenuSpec(nil), c.menus...)
}

func (c contributing) RegisterTasks() []module.TaskSpec {
	return append([]module.TaskSpec(nil), c.tasks...)
}

func (c contributing) Initialize(ctx context.Context) error {
	if c.onInit == nil {
		return nil
	}
	return c.onInit(ctx)
}

func (c contributing) Start(ctx context.Context) error {
	if c.onStart == nil {
		return nil
	}
	return c.onStart(ctx)
}

func (c contributing) Stop(ctx context.Context) error {
	if c.onStop == nil {
		return nil
	}
	return c.onStop(ctx)
}

func systemConfigModule() module.Module {
	return contributing{
		meta: module.Meta{
			Code: CodeSystemConfig, Name: "系统设置", Version: "1.0.0",
			Dependencies: []string{CodeUserCore}, Description: "租户普通系统配置",
		},
		permissions: []module.PermissionSpec{
			{Object: "/api/v1/system/resource-schedule", Action: "GET", Code: "system:resource:read", Label: "资源调度查看"},
			{Object: "/api/v1/system/settings", Action: "GET", Code: "system:config:read", Label: "系统设置查看"},
			{Object: "/api/v1/system/settings", Action: "PUT", Code: "system:config:write", Label: "系统设置修改"},
		},
		menus: []module.MenuSpec{
			{Path: "/settings", LabelKey: "settings", Permission: "/api/v1/system/settings|GET"},
		},
	}
}

func systemSchedulerModule() module.Module {
	return contributing{
		meta: module.Meta{
			Code: CodeScheduler, Name: "定时任务", Version: "1.0.0",
			Dependencies: []string{CodeUserCore}, Description: "统一 Cron 调度",
		},
		permissions: []module.PermissionSpec{
			{Object: "/api/v1/scheduler/jobs", Action: "GET", Code: "system:scheduler:list", Label: "定时任务查看"},
			{Object: "/api/v1/scheduler/jobs", Action: "POST", Code: "system:scheduler:manage", Label: "定时任务变更"},
			{Object: "/api/v1/scheduler/jobs", Action: "PUT", Code: "system:scheduler:update", Label: "定时任务更新"},
			{Object: "/api/v1/scheduler/jobs", Action: "DELETE", Code: "system:scheduler:delete", Label: "定时任务删除"},
		},
		menus: []module.MenuSpec{
			{Path: "/scheduler", LabelKey: "scheduler", Permission: "/api/v1/scheduler/jobs|GET"},
		},
		tasks: []module.TaskSpec{
			{JobKey: "system.idempotency.cleanup", Name: "幂等键清理", CronExpr: "0 */1 * * *", HandlerKey: "system.idempotency.cleanup"},
			{JobKey: "system.security.cleanup", Name: "安全事件清理", CronExpr: "15 */6 * * *", HandlerKey: "system.security.cleanup"},
			{JobKey: "system.userlife.unfreeze_expired", Name: "冻结到期自动解冻", CronExpr: "*/5 * * * *", HandlerKey: "system.userlife.unfreeze_expired"},
		},
		// 启停钩子目前仅作生命周期链路验证；真实 Worker 仍由 app 装配。
		onStart: func(context.Context) error { return nil },
		onStop:  func(context.Context) error { return nil },
	}
}

func systemOpenAPIModule() module.Module {
	return contributing{
		meta: module.Meta{
			Code: CodeOpenAPI, Name: "开放 API", Version: "1.0.0",
			Dependencies: []string{CodeUserCore}, Description: "临时/可配置 API 接入",
		},
		permissions: []module.PermissionSpec{
			{Object: "/api/v1/open-api/endpoints", Action: "GET", Code: "system:openapi:list", Label: "开放 API 查看"},
			{Object: "/api/v1/open-api/endpoints", Action: "POST", Code: "system:openapi:create", Label: "开放 API 创建"},
			{Object: "/api/v1/open-api/endpoints", Action: "PUT", Code: "system:openapi:update", Label: "开放 API 更新"},
			{Object: "/api/v1/open-api/endpoints", Action: "DELETE", Code: "system:openapi:delete", Label: "开放 API 删除"},
		},
		menus: []module.MenuSpec{
			{Path: "/open-api", LabelKey: "openApi", Permission: "/api/v1/open-api/endpoints|GET"},
		},
	}
}
