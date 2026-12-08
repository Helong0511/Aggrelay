// Package userx 提供「用户扩展」能力的数据访问与密码学内核。
//
// 领域约定：平台用户（用户 / 管理员 / 财务 / 营运 / 操作员）与其它类型用户
// （代理 / 客户 / 下游）共用 users 表，由 subject_type 区分；角色只描述权限。
// 本包不新建账号体系，只在同一用户实体上挂载 TOTP 与外部平台身份。
package userx

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// TOTPPeriodSeconds 与 RFC 6238 默认时间步一致，Google Authenticator 使用 30 秒。
	TOTPPeriodSeconds int64 = 30
	// TOTPDigits 是 Google Authenticator 显示的 6 位验证码。
	TOTPDigits = 6
	// TOTPSkewSteps 允许前后各一个时间步，容忍客户端与服务端时钟漂移。
	TOTPSkewSteps int64 = 1
	// SecretBytes 是 RFC 4226 建议的 160 位共享密钥长度。
	SecretBytes = 20
	// PendingTTL 限制待绑定密钥的有效期，避免长期挂着未确认的半成品。
	PendingTTL = 10 * time.Minute
	// ChallengeTTL 是登录二步挑战票据的有效期。
	ChallengeTTL = 5 * time.Minute
	// RecoveryCodeCount 是首次绑定时一次性生成的恢复码数量。
	RecoveryCodeCount = 8
	// MaxVerifyAttempts / VerifyLockDuration 限制验证码暴力尝试。
	MaxVerifyAttempts  = 5
	VerifyLockDuration = 5 * time.Minute
)

var (
	// ErrInvalidCode 表示验证码或恢复码不正确、已过期或已锁定。
	ErrInvalidCode = errors.New("验证码无效")
	// ErrMFANotEnabled 表示该用户尚未开启谷歌验证码。
	ErrMFANotEnabled = errors.New("谷歌验证码未开启")
	// ErrMFAPendingExpired 表示待绑定密钥已过期，需要重新生成。
	ErrMFAPendingExpired = errors.New("待绑定密钥已过期")
	// ErrMFALocked 表示短时间失败次数过多，暂时锁定验证。
	ErrMFALocked = errors.New("验证尝试过多，请稍后重试")
	// ErrChallengeUsed 表示挑战票据已被消费，拒绝重放。
	ErrChallengeUsed = errors.New("挑战票据已使用")
	// ErrInvalidArgument 表示输入不合法。
	ErrInvalidArgument = errors.New("参数不合法")
	// ErrNotFound 表示目标不存在或不属于当前租户。
	ErrNotFound = errors.New("目标不存在")
	// ErrConflict 表示唯一约束冲突。
	ErrConflict = errors.New("记录已存在")
	// ErrProviderUnknown 表示其它平台未在目录登记或已停用。
	ErrProviderUnknown = errors.New("平台未登记或已停用")
	// ErrUserUnavailable 表示登录用户已被停用、锁定或删除。
	ErrUserUnavailable = errors.New("用户不可用")
)

var base32NoPadding = base32.StdEncoding.WithPadding(base32.NoPadding)

// GenerateSecret 生成 160 位随机共享密钥，返回无填充 Base32 字符串。
// 明文只在生成响应里返回一次，随后只以 AES-GCM 密文入库。
func GenerateSecret() (string, error) {
	buf := make([]byte, SecretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 TOTP 密钥失败: %w", err)
	}
	return base32NoPadding.EncodeToString(buf), nil
}

// ProvisioningURI 生成 Google Authenticator 可识别的 otpauth URI。
// issuer 与 account 都做 URL 编码，避免用户名中的特殊字符破坏 URI。
func ProvisioningURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	query := url.Values{}
	query.Set("secret", secret)
	query.Set("issuer", issuer)
	query.Set("algorithm", "SHA1")
	query.Set("digits", strconv.Itoa(TOTPDigits))
	query.Set("period", strconv.FormatInt(TOTPPeriodSeconds, 10))
	return "otpauth://totp/" + label + "?" + query.Encode()
}

// StepAt 把时间换算为 RFC 6238 的计数窗口。
func StepAt(now time.Time) int64 { return now.Unix() / TOTPPeriodSeconds }

// hotp 是 RFC 4226 的 HOTP 计算，digits 参数让单测可以直接跑 RFC 6238 的 8 位向量。
func hotp(secret string, step int64, digits int) (string, error) {
	if step < 0 || digits < 1 || digits > 10 {
		return "", fmt.Errorf("%w: 非法时间步或位数", ErrInvalidArgument)
	}
	key, err := base32NoPadding.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(key) == 0 {
		return "", fmt.Errorf("%w: 密钥不是合法 Base32", ErrInvalidArgument)
	}
	mac := hmac.New(sha1.New, key)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := int(sum[len(sum)-1] & 0x0f)
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	modulus := uint32(1)
	for i := 0; i < digits; i++ {
		modulus *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%modulus), nil
}

// TOTPCodeAt 返回指定时间步的 6 位验证码。
func TOTPCodeAt(secret string, step int64) (string, error) {
	return hotp(secret, step, TOTPDigits)
}

// VerifyTOTP 在 ±TOTPSkewSteps 个时间步内做常量时间比较，返回命中的时间步。
func VerifyTOTP(secret, code string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	current := StepAt(now)
	for delta := -TOTPSkewSteps; delta <= TOTPSkewSteps; delta++ {
		step := current + delta
		if step < 0 {
			continue
		}
		expected, err := TOTPCodeAt(secret, step)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// SecretCipher 用主密钥派生的独立密钥加密 TOTP 共享密钥（AES-256-GCM）。
// 域分隔保证同一 JWT 主密钥不会与登录挑战票据签名密钥复用。
type SecretCipher struct {
	key []byte
	gcm cipher.AEAD
}

// NewSecretCipher 从至少 32 字节的主密钥构造加密器。
func NewSecretCipher(master string) (*SecretCipher, error) {
	if len(master) < 32 {
		return nil, fmt.Errorf("%w: 主密钥至少 32 字节", ErrInvalidArgument)
	}
	sum := sha256.Sum256([]byte("aggrelay-user-mfa-secret-v1|" + master))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, fmt.Errorf("构造 AES 加密器失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("构造 GCM 失败: %w", err)
	}
	return &SecretCipher{key: sum[:], gcm: gcm}, nil
}

// Encrypt 返回 nonce || ciphertext || tag，绝不返回明文。
func (c *SecretCipher) Encrypt(plain string) ([]byte, error) {
	if c == nil || c.gcm == nil || plain == "" {
		return nil, fmt.Errorf("%w: 加密器或明文为空", ErrInvalidArgument)
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("生成随机 nonce 失败: %w", err)
	}
	return c.gcm.Seal(nonce, nonce, []byte(plain), nil), nil
}

// Decrypt 还原共享密钥；密文被篡改时直接报错。
func (c *SecretCipher) Decrypt(blob []byte) (string, error) {
	if c == nil || c.gcm == nil || len(blob) <= c.gcm.NonceSize() {
		return "", fmt.Errorf("%w: 密钥密文不完整", ErrInvalidArgument)
	}
	nonce, payload := blob[:c.gcm.NonceSize()], blob[c.gcm.NonceSize():]
	plain, err := c.gcm.Open(nil, nonce, payload, nil)
	if err != nil {
		return "", fmt.Errorf("解密 TOTP 密钥失败: %w", err)
	}
	return string(plain), nil
}

// GenerateRecoveryCodes 返回明文恢复码与对应的 SHA-256 摘要；明文只返回一次。
func GenerateRecoveryCodes(count int) ([]string, []string, error) {
	if count < 1 || count > 32 {
		return nil, nil, fmt.Errorf("%w: 恢复码数量非法", ErrInvalidArgument)
	}
	plain := make([]string, 0, count)
	hashes := make([]string, 0, count)
	for i := 0; i < count; i++ {
		buf := make([]byte, 16)
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, fmt.Errorf("生成恢复码失败: %w", err)
		}
		code := strings.ToUpper(hex.EncodeToString(buf))
		plain = append(plain, code)
		hashes = append(hashes, HashRecoveryCode(code))
	}
	return plain, hashes, nil
}

// HashRecoveryCode 只做 SHA-256：恢复码本身有 128 位熵，无需慢哈希。
func HashRecoveryCode(code string) string {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	sum := sha256.Sum256([]byte("aggrelay-recovery-v1|" + normalized))
	return hex.EncodeToString(sum[:])
}

// MatchRecoveryCode 在摘要列表中查找命中项，返回下标；比较使用常量时间。
func MatchRecoveryCode(code string, hashes []string) (int, bool) {
	target := HashRecoveryCode(code)
	for i, hash := range hashes {
		if subtle.ConstantTimeCompare([]byte(hash), []byte(target)) == 1 {
			return i, true
		}
	}
	return -1, false
}

// ChallengeTicket 是登录二步的短期无状态票据载荷。
type ChallengeTicket struct {
	TenantID  string `json:"tid"`
	UserID    string `json:"uid"`
	Username  string `json:"un"`
	JTI       string `json:"jti"`
	ExpiresAt int64  `json:"exp"`
}

// TicketManager 签发与校验 HMAC-SHA256 挑战票据，配合 user_mfa_challenge_jtis
// 实现一次性消费（防止同一票据反复换取访问令牌）。
type TicketManager struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewTicketManager 从主密钥派生独立的票据签名密钥。
func NewTicketManager(master string) (*TicketManager, error) {
	if len(master) < 32 {
		return nil, fmt.Errorf("%w: 主密钥至少 32 字节", ErrInvalidArgument)
	}
	sum := sha256.Sum256([]byte("aggrelay-mfa-challenge-ticket-v1|" + master))
	return &TicketManager{key: sum[:], ttl: ChallengeTTL, now: time.Now}, nil
}

func (m *TicketManager) sign(payload string) string {
	mac := hmac.New(sha256.New, m.key)
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Issue 签发 5 分钟有效的挑战票据；jti 为随机标识，消费时由数据库去重。
func (m *TicketManager) Issue(tenantID, userID, username string) (string, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return "", fmt.Errorf("%w: 挑战票据用户标识非法", ErrInvalidArgument)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成挑战票据标识失败: %w", err)
	}
	ticket := ChallengeTicket{
		TenantID:  tenantID,
		UserID:    userID,
		Username:  username,
		JTI:       hex.EncodeToString(nonce),
		ExpiresAt: m.now().Add(m.ttl).Unix(),
	}
	raw, err := json.Marshal(ticket)
	if err != nil {
		return "", fmt.Errorf("序列化挑战票据失败: %w", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + m.sign(payload), nil
}

// Parse 校验签名、有效期与载荷形状；不检查一次性（由 Store 在事务内完成）。
func (m *TicketManager) Parse(raw string) (*ChallengeTicket, error) {
	if m == nil || m.key == nil {
		return nil, fmt.Errorf("%w: 票据管理器未初始化", ErrInvalidArgument)
	}
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("%w: 挑战票据格式非法", ErrInvalidArgument)
	}
	want := m.sign(parts[0])
	if subtle.ConstantTimeCompare([]byte(want), []byte(parts[1])) != 1 {
		return nil, fmt.Errorf("%w: 挑战票据签名不匹配", ErrInvalidArgument)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("%w: 挑战票据载荷非法", ErrInvalidArgument)
	}
	var ticket ChallengeTicket
	if err := json.Unmarshal(decoded, &ticket); err != nil {
		return nil, fmt.Errorf("%w: 挑战票据载荷非法", ErrInvalidArgument)
	}
	if !validUUID(ticket.TenantID) || !validUUID(ticket.UserID) || len(ticket.JTI) < 8 ||
		len(ticket.JTI) > 128 || ticket.ExpiresAt <= m.now().Unix() {
		return nil, fmt.Errorf("%w: 挑战票据已过期或内容非法", ErrInvalidArgument)
	}
	return &ticket, nil
}

func validUUID(raw string) bool {
	_, err := uuid.Parse(strings.TrimSpace(raw))
	return err == nil
}
