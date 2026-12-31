package auth

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	minSecretLength = 32
	minTokenTTL     = time.Minute
	maxTokenTTL     = 24 * time.Hour
)

var (
	// ErrWeakSecret 表示 JWT 密钥强度不足。
	ErrWeakSecret = errors.New("JWT 密钥长度不足")
	// ErrUnexpectedAlgorithm 表示令牌签名算法不在允许列表内。
	ErrUnexpectedAlgorithm = errors.New("JWT 签名算法不受支持")
	// ErrInvalidToken 表示令牌校验失败。
	ErrInvalidToken = errors.New("令牌无效")
	// ErrMissingClaims 表示令牌缺少租户或用户声明。
	ErrMissingClaims = errors.New("令牌缺少必要声明")
	// ErrInvalidIssuerConfig 表示签发方配置不完整或超时不合规。
	ErrInvalidIssuerConfig = errors.New("JWT 签发配置无效")
)

// Claims 是访问令牌声明。租户与用户标识必须同时存在。
type Claims struct {
	TenantID      string `json:"tid"`
	UserID        string `json:"uid"`
	SecurityEpoch int64  `json:"sev"`
	// SessionID 为登录会话标识，用于在线活跃追踪；空值兼容历史令牌。
	SessionID string `json:"sid,omitempty"`
	// Username 为可读登录名，便于前端展示与审计，不参与授权判定。
	Username string `json:"uname,omitempty"`
	jwt.RegisteredClaims
}

// TokenIssuer 负责签发与校验 HS256 访问令牌。
type TokenIssuer struct {
	secret   []byte
	issuer   string
	audience string
	ttl      time.Duration
}

// NewTokenIssuer 构造签发器。密钥至少 32 字节，TTL 限制在 1 分钟到 24 小时。
func NewTokenIssuer(secret, issuer, audience string, ttl time.Duration) (*TokenIssuer, error) {
	if len(secret) < minSecretLength {
		return nil, fmt.Errorf("%w: 至少 %d 字节", ErrWeakSecret, minSecretLength)
	}
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(audience) == "" {
		return nil, fmt.Errorf("%w: issuer 与 audience 不能为空", ErrInvalidIssuerConfig)
	}
	if ttl < minTokenTTL || ttl > maxTokenTTL {
		return nil, fmt.Errorf("%w: TTL 必须在 %v..%v 之间", ErrInvalidIssuerConfig, minTokenTTL, maxTokenTTL)
	}
	return &TokenIssuer{
		secret:   []byte(secret),
		issuer:   issuer,
		audience: audience,
		ttl:      ttl,
	}, nil
}

// Issue 为指定租户和用户签发访问令牌。用户名声明为空。
func (i *TokenIssuer) Issue(tenantID, userID string, now time.Time) (string, error) {
	return i.IssueFor(tenantID, userID, "", now)
}

// IssueFor 为指定租户和用户签发访问令牌，并写入可读用户名声明。
func (i *TokenIssuer) IssueFor(tenantID, userID, username string, now time.Time) (string, error) {
	return i.IssueForWithEpoch(tenantID, userID, username, 0, now)
}

// IssueWithEpoch 为指定租户和用户签发带安全纪元的访问令牌。
func (i *TokenIssuer) IssueWithEpoch(tenantID, userID string, securityEpoch int64, now time.Time) (string, error) {
	return i.IssueForWithEpoch(tenantID, userID, "", securityEpoch, now)
}

// IssueForWithEpoch 签发带用户名与安全纪元的访问令牌。
// 兼容调用可传 0，但数据库中的纪元从 1 起，认证中间件会拒绝旧令牌与兼容令牌。
func (i *TokenIssuer) IssueForWithEpoch(tenantID, userID, username string, securityEpoch int64, now time.Time) (string, error) {
	return i.IssueForWithEpochAndSession(tenantID, userID, username, "", securityEpoch, now)
}

// IssueForWithEpochAndSession 签发带会话标识的访问令牌，供在线状态追踪使用。
func (i *TokenIssuer) IssueForWithEpochAndSession(
	tenantID, userID, username, sessionID string, securityEpoch int64, now time.Time,
) (string, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return "", ErrMissingClaims
	}
	claims := Claims{
		TenantID:      tenantID,
		UserID:        userID,
		SecurityEpoch: securityEpoch,
		SessionID:     strings.TrimSpace(sessionID),
		Username:      strings.TrimSpace(username),
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    i.issuer,
			Subject:   userID,
			Audience:  jwt.ClaimStrings{i.audience},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(i.ttl)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(i.secret)
}

// Verify 校验签名、算法、签发者、受众、有效期与必要声明。
func (i *TokenIssuer) Verify(raw string, now time.Time) (*Claims, error) {
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(raw, claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, ErrUnexpectedAlgorithm
			}
			return i.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(i.issuer),
		jwt.WithAudience(i.audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if !token.Valid {
		return nil, ErrInvalidToken
	}
	if strings.TrimSpace(claims.TenantID) == "" || strings.TrimSpace(claims.UserID) == "" {
		return nil, ErrMissingClaims
	}
	if claims.Subject != claims.UserID {
		return nil, ErrMissingClaims
	}
	return claims, nil
}
