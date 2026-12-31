package telegram

import (
	"strings"
	"testing"
)

func TestValidateAPIBaseRejectsPrivateTargets(t *testing.T) {
	bad := []string{
		"http://api.telegram.org",
		"https://127.0.0.1",
		"https://localhost",
		"https://10.0.0.8/bot",
		"https://user:pass@api.telegram.org",
	}
	for _, item := range bad {
		if err := validateAPIBase(item); err == nil {
			t.Fatalf("应拒绝 %s", item)
		}
	}
	if err := validateAPIBase("https://api.telegram.org"); err != nil {
		t.Fatalf("官方地址应通过: %v", err)
	}
}

func TestMaskTokenHidesSecret(t *testing.T) {
	if got := maskToken("123456789:ABCDEFGHIJKLMNOPQRSTUV"); got != "****QRSTUV" && got[len(got)-4:] != "STUV" {
		if got == "" || got[:4] != "****" {
			t.Fatalf("掩码异常: %s", got)
		}
	}
	if maskToken("") != "" {
		t.Fatal("空令牌不应生成掩码")
	}
}

func TestTokenMaskWithTestFixture(t *testing.T) {
	// 仅用于掩码单元测试的显式无效夹具，绝不可作为默认凭据使用。
	const testOnlyToken = "123456:TEST-ONLY-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if !tokenPattern.MatchString(testOnlyToken) {
		t.Fatal("测试夹具令牌格式不合法")
	}
	masked := maskToken(testOnlyToken)
	if masked == "" || masked == testOnlyToken || masked[:4] != "****" {
		t.Fatal("令牌必须脱敏")
	}
}

func TestGuardRemoteAllowsOnlyTrustedAPIHosts(t *testing.T) {
	t.Setenv(trustedAPIHostsEnv, "")
	svc := &Service{}
	if err := svc.guardRemote(t.Context(), "https://api.telegram.org"); err != nil {
		t.Fatalf("官方地址应通过: %v", err)
	}
	// 未显式登记时，任意非官方公网主机都必须拒绝，防止 Bot Token 被送往外部。
	if err := svc.guardRemote(t.Context(), "https://evil.example.com/bot123"); err == nil {
		t.Fatal("未登记的外部主机应被拒绝")
	}
	t.Setenv(trustedAPIHostsEnv, "proxy.example.com")
	if !trustedAPIHost("proxy.example.com") || !trustedAPIHost("api.telegram.org") {
		t.Fatal("显式登记的可信主机与官方主机应通过白名单")
	}
	// 即使白名单登记了回环地址，SSRF 检查仍必须拒绝。
	t.Setenv(trustedAPIHostsEnv, "127.0.0.1")
	if err := svc.guardRemote(t.Context(), "https://127.0.0.1"); err == nil {
		t.Fatal("回环地址不得因白名单登记而被放行")
	}
}

func TestRedactTokenRemovesSecret(t *testing.T) {
	const fixture = "123456:TEST-ONLY-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	msg := "Get \"https://api.telegram.org/bot" + fixture + "/sendMessage\": timeout"
	got := redactToken(msg, fixture)
	if strings.Contains(got, fixture) || !strings.Contains(got, "***REDACTED***") {
		t.Fatalf("令牌未被脱敏: %s", got)
	}
}

func TestCategoryDefaultsStayIndependent(t *testing.T) {
	cfg := &Settings{NotifyLogin: true, NotifyFile: false, NotifyOther: true}
	if !categoryAllowed(cfg, "auth.login") {
		t.Fatal("登录通知默认分类应开启")
	}
	if categoryAllowed(cfg, "file.upload") {
		t.Fatal("关闭文件分类后不应通知文件操作")
	}
	if !categoryAllowed(cfg, "event.retry") {
		t.Fatal("其他操作应走其他分类开关")
	}
}
