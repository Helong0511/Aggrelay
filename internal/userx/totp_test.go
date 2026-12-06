package userx

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

// RFC 6238 Appendix B 的 SHA1 测试向量（8 位）。
// rfcSecret 是 ASCII "12345678901234567890" 的 Base32 表示。
const rfcSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestRFC6238SHA1Vectors(t *testing.T) {
	// 用 RFC 给定的 ASCII 种子独立核对 Base32 常量，避免测试自身写错。
	seed := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	if seed != rfcSecret {
		t.Fatalf("RFC 种子 Base32 不一致: %s", seed)
	}
	cases := []struct {
		unix  int64
		want  string
		valid bool
	}{
		{59, "94287082", false},
		{1111111109, "07081804", false},
		{1111111111, "14050471", false},
		{1234567890, "89005924", false},
		{2000000000, "69279037", false},
		{20000000000, "65353130", false},
	}
	for _, tc := range cases {
		step := tc.unix / TOTPPeriodSeconds
		got, err := hotp(rfcSecret, step, 8)
		if err != nil {
			t.Fatalf("T=%d 计算失败: %v", tc.unix, err)
		}
		if got != tc.want {
			t.Errorf("T=%d 期望 %s，实际 %s", tc.unix, tc.want, got)
		}
	}
}

func TestVerifyTOTPValidAndSkew(t *testing.T) {
	now := time.Unix(1700000000, 0)
	step := StepAt(now)
	code, err := TOTPCodeAt(rfcSecret, step)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != TOTPDigits {
		t.Fatalf("验证码位数错误: %s", code)
	}
	matchedStep, ok := VerifyTOTP(rfcSecret, code, now)
	if !ok || matchedStep != step {
		t.Fatalf("当前时间步应命中: step=%d matched=%d ok=%v", step, matchedStep, ok)
	}
	// 前后各一个时间步都应被容忍。
	prev, _ := TOTPCodeAt(rfcSecret, step-1)
	if _, ok := VerifyTOTP(rfcSecret, prev, now); !ok {
		t.Error("前一个时间步应被容忍")
	}
	next, _ := TOTPCodeAt(rfcSecret, step+1)
	if _, ok := VerifyTOTP(rfcSecret, next, now); !ok {
		t.Error("后一个时间步应被容忍")
	}
	// 超出窗口两步必须失败。
	far, _ := TOTPCodeAt(rfcSecret, step+3)
	if _, ok := VerifyTOTP(rfcSecret, far, now); ok {
		t.Error("超出容忍窗口的验证码不应通过")
	}
	for _, bad := range []string{"", "12345", "1234567", "abcdef", " 123456 "} {
		if _, ok := VerifyTOTP(rfcSecret, bad, now); ok {
			t.Errorf("非法输入不应通过: %q", bad)
		}
	}
}

func TestGenerateSecretAndProvisioningURI(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base32NoPadding.DecodeString(secret)
	if err != nil || len(decoded) != SecretBytes {
		t.Fatalf("密钥不是 160 位 Base32: len=%d err=%v", len(decoded), err)
	}
	uri := ProvisioningURI("Aggrelay 平台", "alice@example.com", secret)
	for _, part := range []string{
		"otpauth://totp/", "secret=" + secret, "algorithm=SHA1",
		"digits=6", "period=30", "issuer=Aggrelay",
	} {
		if !strings.Contains(uri, part) {
			t.Errorf("otpauth URI 缺少 %q: %s", part, uri)
		}
	}
	if strings.Contains(uri, " ") {
		t.Errorf("otpauth URI 未正确转义: %s", uri)
	}
}

func TestSecretCipherRoundTripAndTamper(t *testing.T) {
	cipher, err := NewSecretCipher(strings.Repeat("m", 40))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewSecretCipher("short"); err == nil {
		t.Fatal("短主密钥必须被拒绝")
	}
	blob, err := cipher.Encrypt("JBSWY3DPEHPK3PXP")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "JBSWY3DPEHPK3PXP") {
		t.Fatal("密文中不得出现明文密钥")
	}
	plain, err := cipher.Decrypt(blob)
	if err != nil || plain != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("解密失败: plain=%q err=%v", plain, err)
	}
	tampered := append([]byte{}, blob...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := cipher.Decrypt(tampered); err == nil {
		t.Fatal("被篡改的密文必须解密失败")
	}
	if _, err := cipher.Decrypt([]byte{1, 2, 3}); err == nil {
		t.Fatal("不完整密文必须解密失败")
	}
	other, _ := NewSecretCipher(strings.Repeat("n", 40))
	if _, err := other.Decrypt(blob); err == nil {
		t.Fatal("不同主密钥不得解开同一密文")
	}
}

func TestRecoveryCodesHashedOnly(t *testing.T) {
	plain, hashes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != RecoveryCodeCount || len(hashes) != RecoveryCodeCount {
		t.Fatal("恢复码数量不符")
	}
	for i, code := range plain {
		if hashes[i] == code {
			t.Fatal("恢复码不得以明文摘要保存")
		}
		if len(hashes[i]) != sha256.Size*2 {
			t.Fatalf("摘要长度错误: %s", hashes[i])
		}
	}
	sum := sha256.Sum256([]byte("aggrelay-recovery-v1|" + plain[0]))
	if hashes[0] != hex.EncodeToString(sum[:]) {
		t.Fatal("恢复码摘要算法不一致")
	}
	index, ok := MatchRecoveryCode(strings.ToLower(plain[2]), hashes)
	if !ok || index != 2 {
		t.Fatalf("恢复码大小写归一化失败: index=%d ok=%v", index, ok)
	}
	if _, ok := MatchRecoveryCode("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF", hashes); ok {
		t.Fatal("不存在的恢复码不应命中")
	}
	if _, _, err := GenerateRecoveryCodes(0); err == nil {
		t.Fatal("非法恢复码数量必须被拒绝")
	}
}

func TestChallengeTicketIssueParseAndExpiry(t *testing.T) {
	manager, err := NewTicketManager(strings.Repeat("t", 40))
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "11111111-1111-1111-1111-111111111111"
	const user = "22222222-2222-2222-2222-222222222222"
	raw, err := manager.Issue(tenant, user, "alice")
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := manager.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if ticket.TenantID != tenant || ticket.UserID != user || ticket.Username != "alice" ||
		len(ticket.JTI) != 32 {
		t.Fatalf("票据载荷错误: %+v", ticket)
	}
	// 载荷是 base64url，直接改第一个字符才能真实模拟篡改（改明文用户名不会生效）。
	parts := strings.SplitN(raw, ".", 2)
	first := "A"
	if parts[0][0] == 'A' {
		first = "B"
	}
	tamperedPayload := first + parts[0][1:] + "." + parts[1]
	for _, bad := range []string{"", "abc", raw + "x", tamperedPayload} {
		if _, err := manager.Parse(bad); err == nil {
			t.Errorf("非法票据不应通过: %q", bad)
		}
	}
	// 过期：把签发时间推到 10 分钟前再校验。
	manager.now = func() time.Time { return time.Now().Add(-10 * time.Minute) }
	past, err := manager.Issue(tenant, user, "alice")
	if err != nil {
		t.Fatal(err)
	}
	manager.now = time.Now
	if _, err := manager.Parse(past); err == nil {
		t.Fatal("过期票据必须被拒绝")
	}
	other, _ := NewTicketManager(strings.Repeat("u", 40))
	if _, err := other.Parse(raw); err == nil {
		t.Fatal("不同主密钥不得验证同一票据")
	}
	if _, err := manager.Issue("not-a-uuid", user, "alice"); err == nil {
		t.Fatal("非法租户标识必须被拒绝")
	}
}
