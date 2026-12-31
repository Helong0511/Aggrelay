package telegram

import (
	"strings"

	"aggrelay/internal/audit"
)

func operationNote(e audit.Event) string {
	if detail := strings.TrimSpace(e.Detail); detail != "" {
		return detail
	}
	return describeReason(e.Reason)
}

func describeReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ""
	}
	if text, ok := reasonLabels[reason]; ok {
		return text
	}
	switch {
	case strings.HasPrefix(reason, "created_user:"):
		return "已创建用户，编号 " + strings.TrimPrefix(reason, "created_user:")
	case strings.HasPrefix(reason, "username:"):
		return "申请用户名 " + strings.TrimPrefix(reason, "username:")
	case strings.HasPrefix(reason, "role_grant_failed:"):
		return "注册已通过，但绑定角色失败：" + strings.TrimPrefix(reason, "role_grant_failed:")
	case strings.HasPrefix(reason, "notification_not_found:"):
		return "通知不存在：" + strings.TrimPrefix(reason, "notification_not_found:")
	case strings.HasPrefix(reason, "notification_read:"):
		return "已标记通知已读：" + strings.TrimPrefix(reason, "notification_read:")
	case strings.HasPrefix(reason, "event_retry:"):
		return "已重试事件：" + strings.TrimPrefix(reason, "event_retry:")
	case strings.HasPrefix(reason, "expired_upload:"):
		return "上传会话已过期：" + strings.TrimPrefix(reason, "expired_upload:")
	case strings.HasPrefix(reason, "purged_file:"):
		return "已清理过期文件：" + strings.TrimPrefix(reason, "purged_file:")
	case strings.HasPrefix(reason, "reconciled_orphan:"):
		return "已核对孤立文件：" + strings.TrimPrefix(reason, "reconciled_orphan:")
	case strings.HasPrefix(reason, "duplicate:"):
		return "收到重复回调：" + strings.TrimPrefix(reason, "duplicate:")
	case strings.HasPrefix(reason, "accepted:"):
		return "已接收回调：" + strings.TrimPrefix(reason, "accepted:")
	case strings.HasPrefix(reason, "obj:"):
		rest := strings.TrimPrefix(reason, "obj:")
		rest = strings.Replace(rest, " act:", "，动作 ", 1)
		return "权限不足，对象 " + rest
	case strings.HasPrefix(reason, "scope:"):
		return "幂等请求范围 " + strings.TrimPrefix(reason, "scope:")
	case strings.HasPrefix(reason, "login_identity_rate_limited:"):
		return "登录尝试过于频繁，用户名 " + strings.TrimPrefix(reason, "login_identity_rate_limited:")
	default:
		return reason
	}
}

// 只读：包内初始化后禁止修改（含嵌套层级），避免并发写入触发 panic 或配置漂移。
var reasonLabels = map[string]string{
	"invalid_credentials":      "用户名或密码错误",
	"invalid_challenge_ticket": "二次验证票据无效或已过期",
	"invalid_mfa_code":         "验证码或恢复码错误",
	"user_unavailable":         "二次验证时账户不可用",
	"mfa_required":             "密码正确，等待输入谷歌验证码或恢复码",
	"mfa_verified":             "二次验证通过",
	"account_locked":           "账户处于临时登录锁定",
	"account_frozen":           "账户已被冻结，无法登录",
	"account_disabled":         "账户已被禁用，无法登录",
	"account_closing":          "账户正在注销处理中，无法登录",
	"account_closed":           "账户已注销，无法登录",
	"account_pending":          "账户尚未激活，无法登录",
	"ip_locked":                "当前来源处于临时登录锁定",
	"closed_identity":          "该用户名或邮箱属于已注销账户，不能再次注册",
	"username_exists":          "用户名已存在",
	"internal_error":           "内部错误",
	"rate_limit_exceeded":      "请求过于频繁",
}
