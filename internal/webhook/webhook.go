// Package webhook 提供外部回调的 HMAC-SHA256 签名校验、时间窗防重放与入站去重。
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// HeaderEventID 是外部事件标识请求头，必填。
	HeaderEventID = "X-Webhook-Event-Id"
	// HeaderEventType 是事件类型请求头，必填。
	HeaderEventType = "X-Webhook-Event-Type"
	// HeaderEventVersion 是事件版本请求头，必填。
	HeaderEventVersion = "X-Webhook-Event-Version"
	// HeaderTimestamp 是 Unix 秒时间戳请求头，必填。
	HeaderTimestamp = "X-Webhook-Timestamp"
	// HeaderNonce 是一次性随机串请求头，必填。
	HeaderNonce = "X-Webhook-Nonce"
	// HeaderSignature 是 HMAC-SHA256 签名请求头，格式为 sha256=<小写十六进制>。
	HeaderSignature = "X-Webhook-Signature"

	// MinSecretBytes 是签名密钥的最小字节数。
	MinSecretBytes = 16
	// signaturePrefix 是签名头的固定前缀。
	signaturePrefix = "sha256="
)

var (
	// ErrInvalidRequest 表示回调缺少必要头或字段格式非法。
	ErrInvalidRequest = errors.New("回调请求无效")
	// ErrInvalidSignature 表示签名、时间戳或密钥校验失败。
	ErrInvalidSignature = errors.New("回调签名无效")
	// ErrUnsupportedVersion 表示事件版本不受支持。
	ErrUnsupportedVersion = errors.New("回调事件版本不受支持")
)

// Meta 是通过校验的回调元数据，不含签名与密钥。
type Meta struct {
	EventID      string
	EventType    string
	EventVersion int
	Nonce        string
	Timestamp    time.Time
}

// Verifier 校验回调签名。密钥只保存在内存；可同时挂载轮换期旧密钥。
type Verifier struct {
	secrets   [][]byte
	tolerance time.Duration
	now       func() time.Time
}

// NewVerifier 构造签名校验器。密钥至少 16 字节，时间窗必须在 30 秒到 15 分钟之间。
// previous 可选，用于密钥轮换窗口内同时接受旧签名。
func NewVerifier(secret []byte, tolerance time.Duration, previous ...[]byte) (*Verifier, error) {
	if len(secret) < MinSecretBytes {
		return nil, fmt.Errorf("回调签名密钥至少 %d 字节", MinSecretBytes)
	}
	if tolerance < 30*time.Second || tolerance > 15*time.Minute {
		return nil, errors.New("回调时间窗必须在 30 秒到 15 分钟之间")
	}
	secrets := [][]byte{append([]byte(nil), secret...)}
	for _, prev := range previous {
		if len(prev) == 0 {
			continue
		}
		if len(prev) < MinSecretBytes {
			return nil, fmt.Errorf("回调轮换旧密钥至少 %d 字节", MinSecretBytes)
		}
		secrets = append(secrets, append([]byte(nil), prev...))
	}
	return &Verifier{
		secrets:   secrets,
		tolerance: tolerance,
		now:       time.Now,
	}, nil
}

// Verify 按方法、路径、请求头与原始请求体验证签名、时间窗与字段格式。
// 先校验字段格式，再校验时间窗，最后用常量时间比较签名。
// 签名串绑定 method、path、event_id、event_type、event_version、nonce，
// 防止改路径或改事件头后复用同一签名。
func (v *Verifier) Verify(method, path string, header http.Header, body []byte) (Meta, error) {
	method = strings.TrimSpace(method)
	path = strings.TrimSpace(path)
	if method == "" || path == "" || path[0] != '/' {
		return Meta{}, fmt.Errorf("%w: 请求方法与路径无效", ErrInvalidRequest)
	}
	eventID := strings.TrimSpace(header.Get(HeaderEventID))
	if !validText(eventID, 1, 200) {
		return Meta{}, fmt.Errorf("%w: %s 必须为 1..200 字节", ErrInvalidRequest, HeaderEventID)
	}
	eventType := strings.TrimSpace(header.Get(HeaderEventType))
	if !validToken(eventType, 1, 128) {
		return Meta{}, fmt.Errorf("%w: %s 必须为小写字母、数字、点、下划线或连字符", ErrInvalidRequest, HeaderEventType)
	}
	versionRaw := strings.TrimSpace(header.Get(HeaderEventVersion))
	version, err := strconv.Atoi(versionRaw)
	if err != nil || version < 1 || version > 1000 {
		return Meta{}, fmt.Errorf("%w: %s 必须为 1..1000 的整数", ErrInvalidRequest, HeaderEventVersion)
	}
	if !SupportedVersion(version) {
		return Meta{}, ErrUnsupportedVersion
	}
	nonce := strings.TrimSpace(header.Get(HeaderNonce))
	if !validVisible(nonce, 8, 128) {
		return Meta{}, fmt.Errorf("%w: %s 必须为 8..128 个可见 ASCII 字符", ErrInvalidRequest, HeaderNonce)
	}
	timestampRaw := strings.TrimSpace(header.Get(HeaderTimestamp))
	seconds, err := strconv.ParseInt(timestampRaw, 10, 64)
	if err != nil || seconds <= 0 {
		return Meta{}, fmt.Errorf("%w: %s 必须为 Unix 秒时间戳", ErrInvalidRequest, HeaderTimestamp)
	}
	signatureRaw := strings.TrimSpace(header.Get(HeaderSignature))
	if !strings.HasPrefix(signatureRaw, signaturePrefix) {
		return Meta{}, fmt.Errorf("%w: %s 必须形如 sha256=<十六进制>", ErrInvalidRequest, HeaderSignature)
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(signatureRaw, signaturePrefix))
	if err != nil || len(provided) != sha256.Size {
		return Meta{}, fmt.Errorf("%w: 签名编码非法", ErrInvalidRequest)
	}

	timestamp := time.Unix(seconds, 0).UTC()
	drift := v.now().UTC().Sub(timestamp)
	if drift < 0 {
		drift = -drift
	}
	if drift > v.tolerance {
		return Meta{}, fmt.Errorf("%w: 时间戳超出允许窗口", ErrInvalidSignature)
	}

	// 版本写入签名时使用规范化十进制，避免 "1" / "01" 等表示漂移。
	versionCanon := strconv.Itoa(version)

	matched := false
	for _, secret := range v.secrets {
		expected := signPayload(secret, timestampRaw, method, path, eventID, eventType, versionCanon, nonce, body)
		if hmac.Equal(expected, provided) {
			matched = true
			break
		}
	}
	if !matched {
		return Meta{}, ErrInvalidSignature
	}

	return Meta{
		EventID:      eventID,
		EventType:    eventType,
		EventVersion: version,
		Nonce:        nonce,
		Timestamp:    timestamp,
	}, nil
}

// Sign 生成签名头取值，供测试与对端联调参考；生产密钥不得出现在日志中。
// 签名内容为长度前缀编码的各语义字段（含 event_type / event_version）与请求体，
// 避免点号拼接导致字段边界歧义（例如 event_id/event_type 互相迁移）。
func (v *Verifier) Sign(timestamp, method, path, eventID, eventType, eventVersion, nonce string, body []byte) string {
	versionCanon := eventVersion
	if n, err := strconv.Atoi(strings.TrimSpace(eventVersion)); err == nil {
		versionCanon = strconv.Itoa(n)
	}
	return signaturePrefix + hex.EncodeToString(
		signPayload(v.secrets[0], timestamp, method, path, eventID, eventType, versionCanon, nonce, body))
}

func signPayload(secret []byte, timestamp, method, path, eventID, eventType, eventVersion, nonce string, body []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	writeLenPrefixed(mac,
		[]byte(timestamp),
		[]byte(method),
		[]byte(path),
		[]byte(eventID),
		[]byte(eventType),
		[]byte(eventVersion),
		[]byte(nonce),
		body,
	)
	return mac.Sum(nil)
}

// writeLenPrefixed 以大端 uint32 长度前缀串联字段，保证字段边界唯一。
func writeLenPrefixed(mac hash.Hash, parts ...[]byte) {
	var lenBuf [4]byte
	for _, part := range parts {
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(part)))
		_, _ = mac.Write(lenBuf[:])
		_, _ = mac.Write(part)
	}
}

// SupportedVersion 判断事件版本是否受支持。当前仅支持版本 1。
func SupportedVersion(version int) bool { return version == 1 }

func validToken(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

func validText(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for _, c := range value {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// validVisible 要求取值只含可打印 ASCII（0x21..0x7e）。
func validVisible(value string, min, max int) bool {
	if len(value) < min || len(value) > max {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x21 || value[i] > 0x7e {
			return false
		}
	}
	return true
}
