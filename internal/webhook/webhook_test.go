package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"
)

const (
	testMethod = http.MethodPost
	testPath   = "/api/v1/webhooks/11111111-1111-1111-1111-111111111111/stripe"
)

func newTestVerifier(t *testing.T) *Verifier {
	t.Helper()
	v, err := NewVerifier([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute)
	if err != nil {
		t.Fatalf("构造校验器失败: %v", err)
	}
	return v
}

func signedHeader(v *Verifier, timestamp string, body []byte) http.Header {
	h := http.Header{}
	h.Set(HeaderEventID, "evt-1001")
	h.Set(HeaderEventType, "payment.succeeded")
	h.Set(HeaderEventVersion, "1")
	h.Set(HeaderTimestamp, timestamp)
	h.Set(HeaderNonce, "nonce-abcdefgh")
	h.Set(HeaderSignature, v.Sign(timestamp, testMethod, testPath, "evt-1001", "payment.succeeded", "1", "nonce-abcdefgh", body))
	return h
}

func TestVerifyAcceptsValidSignature(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001","amount":10}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)

	meta, err := v.Verify(testMethod, testPath, signedHeader(v, timestamp, body), body)
	if err != nil {
		t.Fatalf("合法签名应通过: %v", err)
	}
	if meta.EventID != "evt-1001" || meta.EventType != "payment.succeeded" || meta.EventVersion != 1 {
		t.Fatalf("元数据不匹配: %+v", meta)
	}
}

func TestVerifyRejectsTamperedBody(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(v, timestamp, body)

	if _, err := v.Verify(testMethod, testPath, header, []byte(`{"id":"evt-1002"}`)); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改请求体应返回签名错误, got %v", err)
	}
}

func TestVerifyRejectsTamperedPathOrEventID(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(v, timestamp, body)

	otherPath := "/api/v1/webhooks/22222222-2222-2222-2222-222222222222/stripe"
	if _, err := v.Verify(testMethod, otherPath, header, body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("改路径应返回签名错误, got %v", err)
	}
	header.Set(HeaderEventID, "evt-other")
	if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("改事件标识应返回签名错误, got %v", err)
	}
}

func TestVerifyRejectsTamperedEventTypeOrVersion(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(v, timestamp, body)

	header.Set(HeaderEventType, "payment.failed")
	if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("改事件类型应返回签名错误, got %v", err)
	}

	// 缺少 event_type/version 的旧式签名不得通过。
	mac := hmac.New(sha256.New, v.secrets[0])
	_, _ = mac.Write([]byte(timestamp + "." + testMethod + "." + testPath + ".evt-1001.nonce-abcdefgh."))
	_, _ = mac.Write(body)
	header = signedHeader(v, timestamp, body)
	header.Set(HeaderSignature, signaturePrefix+hex.EncodeToString(mac.Sum(nil)))
	if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("缺少 event_type/version 的旧签名应被拒绝, got %v", err)
	}
}

func TestVerifyRejectsFieldBoundaryMigration(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)

	// 点号拼接时，以下两组字段会生成相同 canonical 串，长度前缀必须区分。
	originalID, originalType := "evt.payment", "succeeded"
	migratedID, migratedType := "evt", "payment.succeeded"

	sig := v.Sign(timestamp, testMethod, testPath, originalID, originalType, "1", "nonce-abcdefgh", body)
	header := http.Header{}
	header.Set(HeaderEventID, migratedID)
	header.Set(HeaderEventType, migratedType)
	header.Set(HeaderEventVersion, "1")
	header.Set(HeaderTimestamp, timestamp)
	header.Set(HeaderNonce, "nonce-abcdefgh")
	header.Set(HeaderSignature, sig)

	if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("字段边界迁移应返回签名错误, got %v", err)
	}

	header.Set(HeaderEventID, originalID)
	header.Set(HeaderEventType, originalType)
	if _, err := v.Verify(testMethod, testPath, header, body); err != nil {
		t.Fatalf("原始字段组合应通过: %v", err)
	}
}

func TestVerifyNormalizesVersionRepresentation(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(v, timestamp, body)
	// "1" 与规范化整数一致；旧点号签名或其它协议不得通过。
	if _, err := v.Verify(testMethod, testPath, header, body); err != nil {
		t.Fatalf("规范化版本签名应通过: %v", err)
	}
}

func TestVerifyRejectsStaleTimestamp(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Add(-10*time.Minute).Unix(), 10)

	if _, err := v.Verify(testMethod, testPath, signedHeader(v, timestamp, body), body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("过期时间戳应被拒绝, got %v", err)
	}
}

func TestVerifyRejectsUnsupportedVersion(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(v, timestamp, body)
	header.Set(HeaderEventVersion, "2")

	if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("不受支持版本应被拒绝, got %v", err)
	}
}

func TestVerifyRejectsMalformedHeaders(t *testing.T) {
	v := newTestVerifier(t)
	body := []byte(`{}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)

	cases := []struct {
		name   string
		mutate func(http.Header)
	}{
		{"缺少事件标识", func(h http.Header) { h.Del(HeaderEventID) }},
		{"事件类型含空格", func(h http.Header) { h.Set(HeaderEventType, "payment failed") }},
		{"缺少 nonce", func(h http.Header) { h.Del(HeaderNonce) }},
		{"缺少时间戳", func(h http.Header) { h.Del(HeaderTimestamp) }},
		{"签名缺少前缀", func(h http.Header) { h.Set(HeaderSignature, "not-a-signature") }},
		{"签名长度非法", func(h http.Header) { h.Set(HeaderSignature, "sha256=abcd") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			header := signedHeader(v, timestamp, body)
			tc.mutate(header)
			if _, err := v.Verify(testMethod, testPath, header, body); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("期望 ErrInvalidRequest, got %v", err)
			}
		})
	}
}

func TestNewVerifierRejectsWeakSecretAndWindow(t *testing.T) {
	if _, err := NewVerifier([]byte("short"), time.Minute); err == nil {
		t.Fatal("过短密钥应被拒绝")
	}
	if _, err := NewVerifier([]byte("0123456789abcdef"), 10*time.Second); err == nil {
		t.Fatal("过小时间窗应被拒绝")
	}
}

func TestVerifyAcceptsPreviousSecretDuringRotation(t *testing.T) {
	current := []byte("0123456789abcdef0123456789abcdef")
	previous := []byte("fedcba9876543210fedcba9876543210")
	v, err := NewVerifier(current, 5*time.Minute, previous)
	if err != nil {
		t.Fatalf("构造双密钥校验器失败: %v", err)
	}
	old, err := NewVerifier(previous, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"id":"evt-1001"}`)
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	header := signedHeader(old, timestamp, body)
	if _, err := v.Verify(testMethod, testPath, header, body); err != nil {
		t.Fatalf("轮换窗口内旧密钥签名应通过: %v", err)
	}
}
