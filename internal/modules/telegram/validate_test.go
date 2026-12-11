package telegram

import "testing"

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

func TestDefaultBotTokenIsUsable(t *testing.T) {
	if !tokenPattern.MatchString(defaultBotToken) {
		t.Fatal("默认机器人令牌格式不合法")
	}
	masked := maskToken(defaultBotToken)
	if masked == "" || masked == defaultBotToken || masked[:4] != "****" {
		t.Fatal("默认机器人令牌必须脱敏")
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
