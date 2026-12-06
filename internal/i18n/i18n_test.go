package i18n

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParseTag(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"zh-CN", "zh-CN", true},
		{"en", "en", true},
		{"en-US", "en-US", true},
		{"ZH-hans-CN", "zh-Hans-CN", true},
		{"zh-Hant-TW", "zh-Hant-TW", true},
		{"pt-BR", "pt-BR", true},
		{"", "", false},
		{"*", "", false},
		{"en, fr", "", false},
	}
	for _, tc := range cases {
		got, err := ParseTag(tc.in)
		if tc.ok && err != nil {
			t.Errorf("ParseTag(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if !tc.ok {
			if err == nil || !errors.Is(err, ErrInvalidTag) {
				t.Errorf("ParseTag(%q) want ErrInvalidTag, got %v", tc.in, err)
			}
			continue
		}
		if got != tc.want {
			t.Errorf("ParseTag(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNegotiate(t *testing.T) {
	supported := []string{"zh-CN", "en"}
	cases := []struct {
		name     string
		accept   string
		explicit string
		want     string
	}{
		{"空请求头回退默认", "", "", "zh-CN"},
		{"精确匹配英文", "en-US,en;q=0.9", "", "en"},
		{"q 值排序优先法文再回退英文", "fr-FR,en;q=0.8,zh;q=0.3", "", "en"},
		{"中文区域回退中文", "zh-TW,zh;q=0.9,en;q=0.5", "", "zh-CN"},
		{"无匹配回退默认", "de-DE,de;q=0.9", "", "zh-CN"},
		{"显式查询参数覆盖请求头", "zh-CN", "en", "en"},
		{"显式非法标签忽略", "en", "not-a-tag!!", "en"},
		{"显式非支持语言回退", "en", "ja-JP", "zh-CN"},
		{"通配符协商", "ja, *;q=0.1", "", "zh-CN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Negotiate(tc.accept, supported, tc.explicit, "")
			if got != tc.want {
				t.Errorf("Negotiate() = %q, want %q", got, tc.want)
			}
		})
	}
	if got := Negotiate("", nil, "", "en"); got != "en" {
		t.Errorf("无支持列表时应返回 fallback，得到 %q", got)
	}
}

func TestCatalogTranslate(t *testing.T) {
	c := NewCatalog("zh-CN")
	if got := c.Translate("en", "内部错误"); got != "内部错误" {
		t.Errorf("空目录应恒等回退，得到 %q", got)
	}
	if err := c.Register("en", map[string]string{
		"内部错误":      "Internal server error",
		" 必须为 UUID": " must be a UUID",
	}); err != nil {
		t.Fatal(err)
	}
	if got := c.Translate("en", "内部错误"); got != "Internal server error" {
		t.Errorf("精确匹配失败: %q", got)
	}
	// 存量拼接文案：<字段名> 必须为 UUID，前缀需原样保留。
	if got := c.Translate("en", "user_id 必须为 UUID"); got != "user_id must be a UUID" {
		t.Errorf("后缀回退失败: %q", got)
	}
	// 缺省语言恒等回退，保证存量中文响应不变。
	if got := c.Translate("zh-CN", "内部错误"); got != "内部错误" {
		t.Errorf("缺省语言应恒等回退: %q", got)
	}
	if got := c.Translate("fr", "内部错误"); got != "内部错误" {
		t.Errorf("未注册语言应恒等回退: %q", got)
	}
	if err := c.Register("*", map[string]string{}); !errors.Is(err, ErrInvalidTag) {
		t.Errorf("注册通配符标签应被拒绝: %v", err)
	}
	if got := c.Coverage("en"); got != 2 {
		t.Errorf("Coverage(en) = %d, want 2", got)
	}
}

func TestDefaultCatalogCoversBuiltinMessages(t *testing.T) {
	if EnglishMessageCount() < 80 {
		t.Fatalf("内置英文条目过少: %d", EnglishMessageCount())
	}
	for _, key := range []string{"内部错误", "未认证", "文件不存在", "请求体不是合法 JSON"} {
		got := Default().Translate("en", key)
		if got == key {
			t.Errorf("内置英文目录缺少 %q 的译文", key)
		}
		if strings.ContainsAny(got, "中文") {
			t.Errorf("译文不应残留中文占位: %q", got)
		}
	}
	if got := Default().Translate("zh-CN", "内部错误"); got != "内部错误" {
		t.Errorf("中文源语言必须恒等回退: %q", got)
	}
}

func TestTimeZone(t *testing.T) {
	loc, err := ParseTimeZone("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	instant := time.Date(2026, time.January, 15, 4, 0, 0, 0, time.UTC)
	if got := instant.In(loc).Format(time.RFC3339); got != "2026-01-15T12:00:00+08:00" {
		t.Errorf("时区转换错误: %q", got)
	}
	if got, err := FormatInstant(instant, "UTC"); err != nil || got != "2026-01-15T04:00:00Z" {
		t.Errorf("UTC 展示错误: %q %v", got, err)
	}
	if _, err := ParseTimeZone("+08:00"); !errors.Is(err, ErrInvalidTimeZone) {
		t.Errorf("固定偏移量必须被拒绝: %v", err)
	}
	if _, err := ParseTimeZone("Mars/Olympus"); !errors.Is(err, ErrInvalidTimeZone) {
		t.Errorf("非法时区必须被拒绝: %v", err)
	}
	if !IsValidTimeZone("Europe/London") || IsValidTimeZone("") {
		t.Error("IsValidTimeZone 判定错误")
	}
}

func TestCharacterSet(t *testing.T) {
	decomposed := "e\u0301" // e + 组合重音
	composed := "\u00e9"    // é
	if got := Normalize(decomposed); got != composed {
		t.Errorf("NFC 规范化失败: %q", got)
	}
	if got := DisplayLength(composed); got != 1 {
		t.Errorf("DisplayLength(é) = %d, want 1", got)
	}
	if ValidUTF8(string([]byte{0xff, 0xfe})) {
		t.Error("非法 UTF-8 必须被拒绝")
	}
	if !ValidUTF8("中文 Mixed テキスト") {
		t.Error("合法多语言文本被误判")
	}
	if !HasControlRunes("a\x00b") || HasControlRunes("普通文本") {
		t.Error("控制字符判定错误")
	}
}
