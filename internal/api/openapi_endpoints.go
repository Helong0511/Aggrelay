package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/apiregistry"
	"aggrelay/internal/auth"
	"aggrelay/internal/coreversion"
	"aggrelay/internal/httpx"
)

const (
	maxOpenAPIBody       = 1 << 20 // 1 MiB：与开放 API 契约声明的请求体上限一致
	maxEchoResponseBytes = 1 << 18 // 256 KiB：限制演示回显响应，避免转义放大
)

// OpenAPIHandler 管理开放 API 定义，并处理固定入口调用。
type OpenAPIHandler struct {
	store    *apiregistry.Store
	handlers *apiregistry.HandlerRegistry
	// 简易进程内分钟限流：endpointID -> window
	mu      sync.Mutex
	buckets map[string]*openRateBucket
}

type openRateBucket struct {
	minute int64
	count  int
}

// NewOpenAPIHandler 构造。
func NewOpenAPIHandler(store *apiregistry.Store, handlers *apiregistry.HandlerRegistry) (*OpenAPIHandler, error) {
	if store == nil || handlers == nil {
		return nil, errors.New("开放 API 依赖不能为空")
	}
	return &OpenAPIHandler{
		store:    store,
		handlers: handlers,
		buckets:  make(map[string]*openRateBucket),
	}, nil
}

// List GET /api/v1/open-api/endpoints
func (h *OpenAPIHandler) List(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	items, err := h.store.List(r.Context(), claims.TenantID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if items == nil {
		items = []apiregistry.Endpoint{}
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// Create POST /api/v1/open-api/endpoints
func (h *OpenAPIHandler) Create(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	var in apiregistry.CreateInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	if _, ok := h.handlers.Get(in.HandlerKey); !ok {
		writeError(w, http.StatusBadRequest, "unknown_handler", "未注册的开放 API 处理器")
		return
	}
	ep, err := h.store.Create(r.Context(), claims.TenantID, in)
	if errors.Is(err, apiregistry.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "开放 API 参数不合法")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("创建开放 API 失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, ep)
}

// Update PUT /api/v1/open-api/endpoints/:endpoint_key
func (h *OpenAPIHandler) Update(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	key := strings.TrimSpace(pathvar.Vars(r)["endpoint_key"])
	var in apiregistry.CreateInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	if _, ok := h.handlers.Get(in.HandlerKey); !ok {
		writeError(w, http.StatusBadRequest, "unknown_handler", "未注册的开放 API 处理器")
		return
	}
	ep, err := h.store.Update(r.Context(), claims.TenantID, key, in)
	if errors.Is(err, apiregistry.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "开放 API 不存在")
		return
	}
	if errors.Is(err, apiregistry.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "开放 API 参数不合法")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, ep)
}

// Delete DELETE /api/v1/open-api/endpoints/:endpoint_key
func (h *OpenAPIHandler) Delete(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	key := strings.TrimSpace(pathvar.Vars(r)["endpoint_key"])
	if err := h.store.Delete(r.Context(), claims.TenantID, key); errors.Is(err, apiregistry.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "开放 API 不存在")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// IssueKey POST /api/v1/open-api/endpoints/:endpoint_key/keys
// 可选 JSON：{"owner_user_id":"<uuid>"}，绑定后随用户生命周期收紧吊销。
func (h *OpenAPIHandler) IssueKey(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	key := strings.TrimSpace(pathvar.Vars(r)["endpoint_key"])
	ownerUserID := ""
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "请求体无效")
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			var body struct {
				OwnerUserID string `json:"owner_user_id"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_request", "请求体必须为 JSON")
				return
			}
			ownerUserID = body.OwnerUserID
		}
	}
	keyID, secret, err := h.store.IssueKey(r.Context(), claims.TenantID, key, ownerUserID)
	if errors.Is(err, apiregistry.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "开放 API 不存在")
		return
	}
	if errors.Is(err, apiregistry.ErrInvalidArgument) {
		writeError(w, http.StatusBadRequest, "invalid_request", "owner_user_id 不合法")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, map[string]string{
		"key_id": keyID,
		"secret": secret,
		"note":   "密钥仅返回一次，请立即保存",
	})
}

// Invoke 固定入口：POST/GET /api/v1/open/:tenant_id/:endpoint_key
func (h *OpenAPIHandler) Invoke(w http.ResponseWriter, r *http.Request) {
	vars := pathvar.Vars(r)
	tenantID := strings.TrimSpace(vars["tenant_id"])
	endpointKey := strings.TrimSpace(vars["endpoint_key"])
	clientIP := httpx.RemoteIP(r)
	requestID := httpx.RequestIDFromContext(r.Context())

	ep, err := h.store.GetByKey(r.Context(), tenantID, endpointKey)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "开放 API 不存在")
		return
	}
	if !strings.EqualFold(r.Method, ep.Method) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "HTTP 方法不匹配")
		return
	}
	if err := apiregistry.AssertCallable(ep, clientIP, time.Now()); err != nil {
		h.rejectOpen(w, r, ep, clientIP, requestID, err)
		return
	}
	if !h.allowRate(ep.ID, ep.RateLimitPerMinute) {
		h.store.LogRequest(r.Context(), ep.TenantID, ep.ID, requestID, clientIP, "rejected", "rate_limited", http.StatusTooManyRequests)
		writeError(w, http.StatusTooManyRequests, "rate_limited", "超出限流")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxOpenAPIBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "读取请求体失败")
		return
	}
	if len(body) > maxOpenAPIBody {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "请求体过大")
		return
	}

	switch ep.AuthType {
	case "none":
	case "api_key":
		keyID := strings.TrimSpace(r.Header.Get("X-API-Key-Id"))
		secret := strings.TrimSpace(r.Header.Get("X-API-Key-Secret"))
		got, err := h.store.VerifyAPIKey(r.Context(), keyID, secret)
		if err != nil || got.ID != ep.ID {
			h.rejectOpen(w, r, ep, clientIP, requestID, apiregistry.ErrUnauthorized)
			return
		}
	case "hmac":
		// HMAC 场景：用 API Key secret 作为签名密钥；key_id 标识密钥。
		keyID := strings.TrimSpace(r.Header.Get("X-API-Key-Id"))
		ts := strings.TrimSpace(r.Header.Get("X-Timestamp"))
		sig := strings.TrimSpace(r.Header.Get("X-Signature"))
		secret := strings.TrimSpace(r.Header.Get("X-API-Key-Secret"))
		if secret == "" {
			h.rejectOpen(w, r, ep, clientIP, requestID, apiregistry.ErrUnauthorized)
			return
		}
		if _, err := h.store.VerifyAPIKey(r.Context(), keyID, secret); err != nil {
			h.rejectOpen(w, r, ep, clientIP, requestID, apiregistry.ErrUnauthorized)
			return
		}
		if err := apiregistry.VerifyHMAC(secret, ts, string(body), sig, 5*time.Minute); err != nil {
			h.rejectOpen(w, r, ep, clientIP, requestID, err)
			return
		}
	default:
		h.rejectOpen(w, r, ep, clientIP, requestID, apiregistry.ErrUnauthorized)
		return
	}

	fn, ok := h.handlers.Get(ep.HandlerKey)
	if !ok {
		h.store.LogRequest(r.Context(), ep.TenantID, ep.ID, requestID, clientIP, "error", "unknown_handler", 500)
		writeError(w, http.StatusInternalServerError, "unknown_handler", "处理器未注册")
		return
	}
	// 将 body 还原给 handler。
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := fn(w, r, *ep); err != nil {
		h.store.LogRequest(r.Context(), ep.TenantID, ep.ID, requestID, clientIP, "error", err.Error(), 500)
		logx.WithContext(r.Context()).Errorf("开放 API 处理失败: %v", err)
		writeError(w, http.StatusInternalServerError, "handler_error", "处理失败")
		return
	}
	h.store.LogRequest(r.Context(), ep.TenantID, ep.ID, requestID, clientIP, "accepted", "", http.StatusOK)
}

func (h *OpenAPIHandler) rejectOpen(w http.ResponseWriter, r *http.Request, ep *apiregistry.Endpoint, ip, reqID string, err error) {
	status := http.StatusForbidden
	code := "forbidden"
	msg := "拒绝访问"
	switch {
	case errors.Is(err, apiregistry.ErrDisabled):
		status, code, msg = http.StatusForbidden, "disabled", "接口已停用"
	case errors.Is(err, apiregistry.ErrExpired):
		status, code, msg = http.StatusForbidden, "expired", "接口已过期"
	case errors.Is(err, apiregistry.ErrUnauthorized):
		status, code, msg = http.StatusUnauthorized, "unauthorized", "认证失败"
	case errors.Is(err, apiregistry.ErrForbiddenIP):
		status, code, msg = http.StatusForbidden, "ip_denied", "IP 不在白名单"
	}
	if ep != nil {
		h.store.LogRequest(r.Context(), ep.TenantID, ep.ID, reqID, ip, "rejected", code, status)
	}
	writeError(w, status, code, msg)
}

func (h *OpenAPIHandler) allowRate(endpointID string, limit int) bool {
	if limit <= 0 {
		limit = 60
	}
	now := time.Now().Unix() / 60
	h.mu.Lock()
	defer h.mu.Unlock()
	b := h.buckets[endpointID]
	if b == nil || b.minute != now {
		h.buckets[endpointID] = &openRateBucket{minute: now, count: 1}
		return true
	}
	if b.count >= limit {
		return false
	}
	b.count++
	return true
}

// EchoOpenHandler 内置演示处理器：严格解析并回显 JSON，不触发任何支付/业务副作用。
// 与所有开放 API 处理器一致，先限体再严格解码（拒绝非法 JSON、空体与尾随垃圾），
// 并对序列化后的响应设置上限，防止 JSON 转义造成请求/响应放大。
func EchoOpenHandler(w http.ResponseWriter, r *http.Request, ep apiregistry.Endpoint) error {
	var payload any
	if err := httpx.DecodeStrict(w, r, maxOpenAPIBody, &payload); err != nil {
		if errors.Is(err, httpx.ErrBodyTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "请求体过大")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		}
		return nil
	}
	encoded, err := json.Marshal(map[string]any{
		"endpoint": ep.EndpointKey,
		"echo":     payload,
		"status":   "ok",
	})
	if err != nil {
		return err
	}
	if len(encoded) > maxEchoResponseBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "回显内容过大")
		return nil
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, err = w.Write(encoded)
	return err
}

// PingOpenHandler 连通性探测；仅返回 ok，不含敏感信息。
func PingOpenHandler(w http.ResponseWriter, r *http.Request, ep apiregistry.Endpoint) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(map[string]any{
		"endpoint": ep.EndpointKey,
		"status":   "ok",
		"pong":     true,
	})
}

// VersionOpenHandler 返回母版核心版本信息（不含密钥与内部地址）。
func VersionOpenHandler(w http.ResponseWriter, r *http.Request, ep apiregistry.Endpoint) error {
	info := coreversion.Info()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(map[string]any{
		"endpoint":     ep.EndpointKey,
		"product":      info["product"],
		"core_version": info["core_version"],
		"codename":     info["codename"],
		"status":       "ok",
	})
}
