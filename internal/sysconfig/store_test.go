package sysconfig

import (
	"testing"
)

func TestForbiddenKeys(t *testing.T) {
	for _, key := range []string{"db.password", "jwt_secret", "api_key_value", "token.refresh"} {
		if !isForbiddenKey(key) {
			t.Fatalf("应禁止密钥类配置键: %s", key)
		}
	}
	if isForbiddenKey("system.name") {
		t.Fatal("system.name 不应被禁止")
	}
}

func TestValidateTypedValue(t *testing.T) {
	if err := validateTypedValue("number", "20"); err != nil {
		t.Fatal(err)
	}
	if err := validateTypedValue("boolean", "true"); err != nil {
		t.Fatal(err)
	}
	if err := validateTypedValue("boolean", "yes"); err == nil {
		t.Fatal("非法布尔值应失败")
	}
}
