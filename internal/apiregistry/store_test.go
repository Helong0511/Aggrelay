package apiregistry

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestAssertCallable(t *testing.T) {
	ep := &Endpoint{Enabled: true}
	if err := AssertCallable(ep, "127.0.0.1", time.Now()); err != nil {
		t.Fatal(err)
	}
	ep.Enabled = false
	if err := AssertCallable(ep, "127.0.0.1", time.Now()); err != ErrDisabled {
		t.Fatalf("期望 ErrDisabled，得到 %v", err)
	}
}

func TestIPAllowlist(t *testing.T) {
	if err := checkIPAllowlist("127.0.0.1,10.0.0.0/8", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := checkIPAllowlist("10.0.0.0/8", "127.0.0.1"); err != ErrForbiddenIP {
		t.Fatalf("期望 IP 拒绝，得到 %v", err)
	}
}

func TestVerifyHMAC(t *testing.T) {
	secret := "test-secret"
	ts := time.Now().UTC().Format(time.RFC3339)
	body := `{"ok":true}`
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(ts + "." + body))
	sig := hex.EncodeToString(mac.Sum(nil))
	if err := VerifyHMAC(secret, ts, body, sig, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := VerifyHMAC(secret, ts, body, "deadbeef", time.Minute); err != ErrUnauthorized {
		t.Fatalf("期望签名失败，得到 %v", err)
	}
}
