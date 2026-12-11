package telegram

import (
	"context"

	"aggrelay/internal/platform/module"
)

// Code 是平台模块编码。
const Code = "notify.telegram"

type registered struct{}

// Module 返回可注册的 Telegram 通知模块身份。
func Module() module.Module { return registered{} }

func (registered) Meta() module.Meta {
	return module.Meta{
		Code:         Code,
		Name:         "Telegram 通知",
		Version:      "1.0.0",
		Dependencies: []string{"user.core"},
		Description:  "将后台操作推送到 Telegram，配置保存在数据表并可热更新",
	}
}

func (registered) RegisterPermissions() []module.PermissionSpec {
	return []module.PermissionSpec{
		{Object: "/api/v1/telegram/settings", Action: "GET", Code: "telegram:settings:read", Label: "Telegram 通知查看"},
		{Object: "/api/v1/telegram/settings", Action: "PUT", Code: "telegram:settings:write", Label: "Telegram 通知修改"},
		{Object: "/api/v1/telegram/test", Action: "POST", Code: "telegram:test:send", Label: "Telegram 通知测试"},
	}
}

func (registered) RegisterMenus() []module.MenuSpec {
	return []module.MenuSpec{
		{Path: "/telegram", LabelKey: "telegramNotify", Permission: "/api/v1/telegram/settings|GET"},
	}
}

func (registered) Initialize(context.Context) error { return nil }
func (registered) Start(context.Context) error      { return nil }
func (registered) Stop(context.Context) error       { return nil }
