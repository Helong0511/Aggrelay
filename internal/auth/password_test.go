package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	encoded, err := HashPassword("S3cure-密码-2026")
	if err != nil {
		t.Fatalf("哈希失败: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("哈希格式不符合预期: %s", encoded)
	}

	ok, err := VerifyPassword(encoded, "S3cure-密码-2026")
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if !ok {
		t.Fatal("正确密码应校验通过")
	}

	ok, err = VerifyPassword(encoded, "wrong-password")
	if err != nil {
		t.Fatalf("错误密码不应返回解析错误: %v", err)
	}
	if ok {
		t.Fatal("错误密码不应校验通过")
	}
}

func TestHashUsesRandomSalt(t *testing.T) {
	first, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("哈希失败: %v", err)
	}
	second, err := HashPassword("same-password")
	if err != nil {
		t.Fatalf("哈希失败: %v", err)
	}
	if first == second {
		t.Fatal("相同密码两次哈希不应相同")
	}
}

func TestVerifyRejectsMalformedHash(t *testing.T) {
	cases := []string{
		"",
		"plain-text",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=16$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=19456,t=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=abc,t=2,p=1$c2FsdA$aGFzaA",
	}
	for _, encoded := range cases {
		if _, err := VerifyPassword(encoded, "password"); !errors.Is(err, ErrInvalidHash) &&
			!errors.Is(err, ErrIncompatibleVersion) {
			t.Fatalf("非法哈希 %q 应被拒绝，实际错误: %v", encoded, err)
		}
	}
}

func TestVerifyRejectsExcessiveArgonParams(t *testing.T) {
	// 内存参数超过上限时必须在计算前拒绝，避免资源耗尽。
	encoded := "$argon2id$v=19$m=1048576,t=2,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNo"
	if _, err := VerifyPassword(encoded, "password"); !errors.Is(err, ErrInvalidHash) {
		t.Fatalf("超大内存参数应被拒绝，实际错误: %v", err)
	}
}

func TestHashRejectsOverlongPassword(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("a", maxPasswordBytes+1)); !errors.Is(err, ErrPasswordTooLong) {
		t.Fatalf("超长密码应被拒绝，实际错误: %v", err)
	}
}
