package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func newTestIssuer(t *testing.T) *TokenIssuer {
	t.Helper()
	issuer, err := NewTokenIssuer(testSecret, "aggrelay", "aggrelay-api", 15*time.Minute)
	if err != nil {
		t.Fatalf("创建签发器失败: %v", err)
	}
	return issuer
}

func TestIssueAndVerify(t *testing.T) {
	issuer := newTestIssuer(t)
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)

	raw, err := issuer.Issue("tenant-1", "user-1", now)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	claims, err := issuer.Verify(raw, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if claims.TenantID != "tenant-1" || claims.UserID != "user-1" {
		t.Fatalf("声明不匹配: %+v", claims)
	}
}

func TestIssueWithEpochIncludesSecurityEpoch(t *testing.T) {
	issuer := newTestIssuer(t)
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	raw, err := issuer.IssueWithEpoch("tenant-1", "user-1", 7, now)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	claims, err := issuer.Verify(raw, now)
	if err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	if claims.SecurityEpoch != 7 {
		t.Fatalf("安全纪元期望 7，实际 %d", claims.SecurityEpoch)
	}
}

func TestVerifyRejectsExpiredToken(t *testing.T) {
	issuer := newTestIssuer(t)
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	raw, err := issuer.Issue("tenant-1", "user-1", now)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	if _, err := issuer.Verify(raw, now.Add(16*time.Minute)); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("过期令牌应校验失败，实际错误: %v", err)
	}
}

func TestVerifyRejectsWrongIssuerOrAudience(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	raw, err := newTestIssuer(t).Issue("tenant-1", "user-1", now)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}

	otherIssuer, err := NewTokenIssuer(testSecret, "other-issuer", "aggrelay-api", 15*time.Minute)
	if err != nil {
		t.Fatalf("创建签发器失败: %v", err)
	}
	if _, err := otherIssuer.Verify(raw, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("签发者不匹配应失败，实际错误: %v", err)
	}

	otherAudience, err := NewTokenIssuer(testSecret, "aggrelay", "other-api", 15*time.Minute)
	if err != nil {
		t.Fatalf("创建签发器失败: %v", err)
	}
	if _, err := otherAudience.Verify(raw, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("受众不匹配应失败，实际错误: %v", err)
	}
}

func TestVerifyRejectsTamperedToken(t *testing.T) {
	issuer := newTestIssuer(t)
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	raw, err := issuer.Issue("tenant-1", "user-1", now)
	if err != nil {
		t.Fatalf("签发失败: %v", err)
	}
	tampered := raw[:len(raw)-1] + "x"
	if _, err := issuer.Verify(tampered, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("被篡改的令牌应失败，实际错误: %v", err)
	}
}

func TestVerifyRejectsUnexpectedAlgorithm(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	claims := Claims{
		TenantID: "tenant-1",
		UserID:   "user-1",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "aggrelay",
			Subject:   "user-1",
			Audience:  jwt.ClaimStrings{"aggrelay-api"},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("构造 HS512 令牌失败: %v", err)
	}
	if _, err := newTestIssuer(t).Verify(raw, now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("非允许算法应失败，实际错误: %v", err)
	}
}

func TestVerifyRejectsMissingClaims(t *testing.T) {
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "aggrelay",
			Subject:   "user-1",
			Audience:  jwt.ClaimStrings{"aggrelay-api"},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(15 * time.Minute)),
		},
	}
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("构造令牌失败: %v", err)
	}
	if _, err := newTestIssuer(t).Verify(raw, now); !errors.Is(err, ErrMissingClaims) {
		t.Fatalf("缺少租户声明应失败，实际错误: %v", err)
	}
}

func TestIssueRequiresTenantAndUser(t *testing.T) {
	issuer := newTestIssuer(t)
	now := time.Now()
	if _, err := issuer.Issue("", "user-1", now); !errors.Is(err, ErrMissingClaims) {
		t.Fatalf("空租户应失败，实际错误: %v", err)
	}
	if _, err := issuer.Issue("tenant-1", "", now); !errors.Is(err, ErrMissingClaims) {
		t.Fatalf("空用户应失败，实际错误: %v", err)
	}
}

func TestNewTokenIssuerValidation(t *testing.T) {
	if _, err := NewTokenIssuer(strings.Repeat("a", minSecretLength-1), "aggrelay", "aggrelay-api", time.Minute); !errors.Is(err, ErrWeakSecret) {
		t.Fatalf("弱密钥应被拒绝，实际错误: %v", err)
	}
	if _, err := NewTokenIssuer(testSecret, "", "aggrelay-api", time.Minute); !errors.Is(err, ErrInvalidIssuerConfig) {
		t.Fatalf("空 issuer 应被拒绝，实际错误: %v", err)
	}
	if _, err := NewTokenIssuer(testSecret, "aggrelay", "aggrelay-api", time.Second); !errors.Is(err, ErrInvalidIssuerConfig) {
		t.Fatalf("过短 TTL 应被拒绝，实际错误: %v", err)
	}
	if _, err := NewTokenIssuer(testSecret, "aggrelay", "aggrelay-api", 25*time.Hour); !errors.Is(err, ErrInvalidIssuerConfig) {
		t.Fatalf("过长 TTL 应被拒绝，实际错误: %v", err)
	}
}
