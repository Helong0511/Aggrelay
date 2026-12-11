package telegram

import (
	"strings"
	"testing"

	"aggrelay/internal/audit"
)

func TestFormatLoginSuccessUsesReadableFields(t *testing.T) {
	text := formatOperation(audit.Event{
		Action:   audit.ActionLogin,
		Result:   audit.ResultSuccess,
		Resource: audit.ResourceSession,
		UserID:   "483d9f0c-8844-46bb-8c69-ae292c4f77f0",
		Username: "admin",
		ClientIP: "203.0.113.44",
	})
	for _, want := range []string{"动作: 登录", "结果: 成功", "操作人: admin", "来源: 203.0.113.44"} {
		if !strings.Contains(text, want) {
			t.Fatalf("登录通知缺少 %q: %s", want, text)
		}
	}
	if strings.Contains(text, "auth.login") || strings.Contains(text, "483d9f0c-8844-46bb-8c69-ae292c4f77f0") {
		t.Fatalf("登录通知不应展示动作编码或用户标识: %s", text)
	}
}

func TestEscapeTelegramTextProtectsMarkdownUnderscore(t *testing.T) {
	got := escapeTelegramText("Markdown", "说明: invalid_credentials\n操作人: locktgt_cfuqsw")
	if got != "说明: invalid\\_credentials\n操作人: locktgt\\_cfuqsw" {
		t.Fatalf("Markdown 下划线应转义，实际 %q", got)
	}
	if escapeTelegramText("", "invalid_credentials") != "invalid_credentials" {
		t.Fatal("未设置解析模式时不应改写正文")
	}
}

func TestFormatLoginFailureExplainsUnknownUsername(t *testing.T) {
	text := formatOperation(audit.Event{
		Action:   audit.ActionLogin,
		Result:   audit.ResultFailure,
		Resource: audit.ResourceSession,
		Username: "ghost",
		Reason:   "invalid_credentials",
		Detail:   "无效的用户名：ghost 不存在",
		ClientIP: "203.0.113.44",
	})
	if !strings.Contains(text, "说明: 无效的用户名：ghost 不存在") {
		t.Fatalf("登录失败通知应写明无效的用户名: %s", text)
	}
	if strings.Contains(text, "invalid_credentials") {
		t.Fatalf("登录失败通知不应展示内部原因码: %s", text)
	}
}

func TestFormatLoginFailureTranslatesReasonCode(t *testing.T) {
	text := formatOperation(audit.Event{
		Action:   audit.ActionLogin,
		Result:   audit.ResultFailure,
		Resource: audit.ResourceSession,
		Reason:   "invalid_credentials",
		ClientIP: "203.0.113.44",
	})
	if !strings.Contains(text, "说明: 用户名或密码错误") {
		t.Fatalf("未提供详细说明时应翻译原因码: %s", text)
	}
}

func TestFormatLoginLockNamesLockedUser(t *testing.T) {
	text := formatOperation(audit.Event{
		Action:   audit.ActionLoginLock,
		Result:   audit.ResultFailure,
		Resource: audit.ResourceSession,
		UserID:   "483d9f0c-8844-46bb-8c69-ae292c4f77f0",
		Username: "admin",
		Reason:   "用户 admin 因连续登录失败被暂时锁定 15 分钟",
		ClientIP: "203.0.113.44",
	})
	for _, want := range []string{"【登录锁定】", "动作: 登录锁定", "操作人: admin", "来源: 203.0.113.44"} {
		if !strings.Contains(text, want) {
			t.Fatalf("锁定通知缺少 %q: %s", want, text)
		}
	}
}
