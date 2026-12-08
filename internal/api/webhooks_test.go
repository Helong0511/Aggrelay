package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/event"
	"aggrelay/internal/webhook"
)

const testWebhookSecret = "0123456789abcdef0123456789abcdef"

type stubWebhookStore struct {
	inserted bool
	err      error
	hits     int
	inbound  *webhook.Inbound
	outbox   *event.Event
}

func (s *stubWebhookStore) Record(_ context.Context, in *webhook.Inbound, outbox *event.Event) (bool, error) {
	s.hits++
	s.inbound = in
	s.outbox = outbox
	if s.err != nil {
		return false, s.err
	}
	return s.inserted, nil
}

type webhookFixture struct {
	store    *stubWebhookStore
	recorder *stubRecorder
	verifier *webhook.Verifier
	handler  *WebhookHandler
}

func newWebhookFixture(t *testing.T, store *stubWebhookStore) *webhookFixture {
	t.Helper()
	verifier, err := webhook.NewVerifier([]byte(testWebhookSecret), 5*time.Minute)
	if err != nil {
		t.Fatalf("构造校验器失败: %v", err)
	}
	recorder := &stubRecorder{}
	handler, err := NewWebhookHandler(verifier, store, recorder)
	if err != nil {
		t.Fatalf("构造回调处理器失败: %v", err)
	}
	return &webhookFixture{store: store, recorder: recorder, verifier: verifier, handler: handler}
}

func newWebhookRequest(t *testing.T, v *webhook.Verifier, tenantID, provider string, body []byte) *http.Request {
	t.Helper()
	path := "/api/v1/webhooks/" + tenantID + "/" + provider
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
	timestamp := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	eventID := "evt-9001"
	nonce := "nonce-12345678"
	r.Header.Set(webhook.HeaderEventID, eventID)
	r.Header.Set(webhook.HeaderEventType, "payment.succeeded")
	r.Header.Set(webhook.HeaderEventVersion, "1")
	r.Header.Set(webhook.HeaderTimestamp, timestamp)
	r.Header.Set(webhook.HeaderNonce, nonce)
	r.Header.Set(webhook.HeaderSignature, v.Sign(timestamp, http.MethodPost, path, eventID, "payment.succeeded", "1", nonce, body))
	return pathvar.WithVars(r, map[string]string{"tenant_id": tenantID, "provider": provider})
}

func TestWebhookReceiveAcceptsAndPersists(t *testing.T) {
	store := &stubWebhookStore{inserted: true}
	fixture := newWebhookFixture(t, store)
	tenantID := uuid.NewString()
	body := []byte(`{"id":"evt-9001","amount":10}`)

	response := httptest.NewRecorder()
	fixture.handler.Receive(response, newWebhookRequest(t, fixture.verifier, tenantID, "stripe", body))

	if response.Code != http.StatusAccepted {
		t.Fatalf("首次接收应返回 202, got %d body=%s", response.Code, response.Body.String())
	}
	if store.hits != 1 || store.inbound == nil || store.outbox == nil {
		t.Fatalf("应调用一次存储并写入入站与 Outbox: %+v", store)
	}
	if store.inbound.TenantID != tenantID || store.inbound.Provider != "stripe" ||
		store.inbound.ExternalEventID != "evt-9001" {
		t.Fatalf("入站字段不匹配: %+v", store.inbound)
	}
	if store.outbox.SourceSystem != "stripe" || store.outbox.SourceEventID != "evt-9001" {
		t.Fatalf("Outbox 字段不匹配: %+v", store.outbox)
	}
	if len(fixture.recorder.events) != 1 || fixture.recorder.events[0].Action != "webhook.receive" {
		t.Fatalf("应写入回调审计: %+v", fixture.recorder.events)
	}

	var payload map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if payload["status"] != "accepted" || payload["event_id"] != "evt-9001" {
		t.Fatalf("响应内容不匹配: %v", payload)
	}
}

func TestWebhookReceiveDuplicateReturnsOK(t *testing.T) {
	store := &stubWebhookStore{inserted: false}
	fixture := newWebhookFixture(t, store)
	body := []byte(`{"id":"evt-9001"}`)

	response := httptest.NewRecorder()
	fixture.handler.Receive(response, newWebhookRequest(t, fixture.verifier, uuid.NewString(), "stripe", body))

	if response.Code != http.StatusOK {
		t.Fatalf("重复回调应返回 200, got %d", response.Code)
	}
	if !strings.Contains(response.Body.String(), `"duplicate"`) {
		t.Fatalf("响应应标记 duplicate: %s", response.Body.String())
	}
}

func TestWebhookReceiveRejectsInvalidSignature(t *testing.T) {
	store := &stubWebhookStore{inserted: true}
	fixture := newWebhookFixture(t, store)
	body := []byte(`{"id":"evt-9001"}`)
	r := newWebhookRequest(t, fixture.verifier, uuid.NewString(), "stripe", body)
	r.Header.Set(webhook.HeaderSignature, "sha256="+strings.Repeat("0", 64))

	response := httptest.NewRecorder()
	fixture.handler.Receive(response, r)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("非法签名应返回 401, got %d", response.Code)
	}
	if store.hits != 0 {
		t.Fatal("签名失败不得写入存储")
	}
	if !strings.Contains(response.Body.String(), "invalid_signature") {
		t.Fatalf("错误码不匹配: %s", response.Body.String())
	}
}

func TestWebhookReceiveWithoutSecretReturnsUnavailable(t *testing.T) {
	handler, err := NewWebhookHandler(nil, &stubWebhookStore{}, nil)
	if err != nil {
		t.Fatalf("构造处理器失败: %v", err)
	}
	response := httptest.NewRecorder()
	handler.Receive(response, httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/x/y", strings.NewReader("{}")))

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("未配置密钥应返回 503, got %d", response.Code)
	}
	if !strings.Contains(response.Body.String(), "webhook_not_configured") {
		t.Fatalf("错误码不匹配: %s", response.Body.String())
	}
}

func TestWebhookReceiveRejectsInvalidTenantAndStoreError(t *testing.T) {
	fixture := newWebhookFixture(t, &stubWebhookStore{inserted: true})
	body := []byte(`{"id":"evt-9001"}`)

	response := httptest.NewRecorder()
	fixture.handler.Receive(response, newWebhookRequest(t, fixture.verifier, "not-a-uuid", "stripe", body))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("非法租户应返回 400, got %d", response.Code)
	}

	fixture = newWebhookFixture(t, &stubWebhookStore{err: errors.New("db down")})
	response = httptest.NewRecorder()
	fixture.handler.Receive(response, newWebhookRequest(t, fixture.verifier, uuid.NewString(), "stripe", body))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("存储失败应返回 500, got %d", response.Code)
	}
}
