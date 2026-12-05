package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/audit"
	"aggrelay/internal/event"
	"aggrelay/internal/httpx"
	"aggrelay/internal/webhook"
)

const (
	// maxWebhookBodyBytes 是外部回调请求体的字节上限。
	maxWebhookBodyBytes = 64 << 10
)

// webhookStore 抽象回调入站持久化，*webhook.PostgresStore 已实现。
type webhookStore interface {
	Record(ctx context.Context, in *webhook.Inbound, outbox *event.Event) (bool, error)
}

// WebhookHandler 接收外部回调：校验签名与时间窗，按外部事件标识幂等落库，
// 并在同一事务内追加 Outbox 事件。
type WebhookHandler struct {
	verifier *webhook.Verifier
	store    webhookStore
	audit    audit.Recorder
}

// NewWebhookHandler 构造回调处理器。verifier 为空表示未配置签名密钥，
// 此时接口返回 503；recorder 为空时不写审计。
func NewWebhookHandler(verifier *webhook.Verifier, store webhookStore, recorder audit.Recorder) (*WebhookHandler, error) {
	if store == nil {
		return nil, errors.New("回调处理器依赖不能为空")
	}
	return &WebhookHandler{verifier: verifier, store: store, audit: recorder}, nil
}

// Receive 处理 POST /api/v1/webhooks/{tenant_id}/{provider}。
// 签名、时间戳、nonce、事件版本与事件标识任一不合法即拒绝；
// 重复回调返回 200 duplicate，首次接收返回 202 accepted。
func (h *WebhookHandler) Receive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.verifier == nil {
		writeError(w, http.StatusServiceUnavailable, "webhook_not_configured", "回调签名密钥未配置")
		return
	}
	tenantID := strings.TrimSpace(pathvar.Vars(r)["tenant_id"])
	if _, err := uuid.Parse(tenantID); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_webhook_request", "租户标识必须为 UUID")
		return
	}
	provider := strings.TrimSpace(pathvar.Vars(r)["provider"])
	if !validProvider(provider) {
		writeError(w, http.StatusBadRequest, "invalid_webhook_request",
			"provider 必须为 1..64 字节的小写字母、数字、点、下划线或连字符")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过上限")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_webhook_request", "读取请求体失败")
		return
	}
	if len(body) == 0 || !json.Valid(body) {
		writeError(w, http.StatusBadRequest, "invalid_webhook_request", "请求体必须为合法 JSON")
		return
	}

	meta, err := h.verifier.Verify(r.Method, r.URL.Path, r.Header, body)
	if err != nil {
		switch {
		case errors.Is(err, webhook.ErrUnsupportedVersion):
			writeError(w, http.StatusBadRequest, "unsupported_event_version", "事件版本不受支持")
		case errors.Is(err, webhook.ErrInvalidSignature):
			writeError(w, http.StatusUnauthorized, "invalid_signature", "回调签名无效")
		case errors.Is(err, webhook.ErrInvalidRequest):
			writeError(w, http.StatusBadRequest, "invalid_webhook_request", err.Error())
		default:
			logx.WithContext(r.Context()).Errorf("校验回调失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		}
		return
	}

	inbound := &webhook.Inbound{
		ID:              uuid.NewString(),
		TenantID:        tenantID,
		Provider:        provider,
		ExternalEventID: meta.EventID,
		EventType:       meta.EventType,
		EventVersion:    meta.EventVersion,
		Nonce:           meta.Nonce,
		Payload:         body,
		ReceivedAt:      time.Now().UTC(),
	}
	outbox := &event.Event{
		ID:            uuid.NewString(),
		TenantID:      tenantID,
		EventType:     meta.EventType,
		EventVersion:  meta.EventVersion,
		SourceSystem:  provider,
		SourceEventID: meta.EventID,
		AggregateType: "webhook",
		AggregateID:   meta.EventID,
		TraceID:       httpx.RequestIDFromContext(r.Context()),
		Payload:       body,
		OccurredAt:    meta.Timestamp,
	}

	inserted, err := h.store.Record(r.Context(), inbound, outbox)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("持久化回调失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !inserted {
		h.record(r, tenantID, audit.ResultSuccess, "duplicate:"+provider+":"+meta.EventID)
		writeJSON(w, http.StatusOK, map[string]string{
			"status":   "duplicate",
			"event_id": meta.EventID,
		})
		return
	}

	h.record(r, tenantID, audit.ResultSuccess, "accepted:"+provider+":"+meta.EventID)
	writeJSON(w, http.StatusAccepted, map[string]string{
		"status":   "accepted",
		"event_id": meta.EventID,
	})
}

// record 同步写回调审计，不记录签名、密钥或请求体；失败只记运行日志。
func (h *WebhookHandler) record(r *http.Request, tenantID, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	entry := audit.Event{
		TenantID:  tenantID,
		Action:    audit.ActionWebhookReceive,
		Resource:  audit.ResourceWebhook,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, entry); err != nil {
		logx.WithContext(r.Context()).Errorf("写入回调审计失败: %v", err)
	}
}

func validProvider(value string) bool {
	if len(value) < 1 || len(value) > 64 {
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
