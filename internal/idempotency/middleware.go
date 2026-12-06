package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/i18n"
	"aggrelay/internal/metrics"
)

const (
	// HeaderKey 是客户端传入幂等键的请求头。
	HeaderKey = "Idempotency-Key"
	// ReplayHeader 标记响应来自幂等记录重放。
	ReplayHeader = "Idempotency-Replayed"
	// MinKeyLength 是幂等键的字节长度下限。
	MinKeyLength = 8
	// MaxKeyLength 是幂等键的字节长度上限。
	MaxKeyLength = 128
	// maxRequestBodyBytes 是参与摘要计算的请求体上限。
	maxRequestBodyBytes = 1 << 20
	// finishTimeout 是写回或释放幂等记录的独立超时，不受客户端断连影响。
	finishTimeout = 3 * time.Second
)

// Middleware 为写操作提供幂等保障：先占位，再执行，最后写回响应快照。
type Middleware struct {
	store     Store
	audit     audit.Recorder
	retention time.Duration
	lease     time.Duration
	now       func() time.Time
}

// New 构造幂等中间件。recorder 为空时不写审计。
func New(store Store, recorder audit.Recorder) (*Middleware, error) {
	if store == nil {
		return nil, errors.New("幂等中间件依赖不能为空")
	}
	return &Middleware{
		store:     store,
		audit:     recorder,
		retention: DefaultRetention,
		lease:     DefaultLease,
		now:       time.Now,
	}, nil
}

// Wrap 包裹写处理器。缺少认证声明返回 401，缺少或非法幂等键返回 400，
// 同键不同请求返回 409，重复请求直接重放首次响应。
func (m *Middleware) Wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := auth.ClaimsFromContext(r.Context())
		if !ok || claims == nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "未认证", true)
			return
		}

		key := strings.TrimSpace(r.Header.Get(HeaderKey))
		if !validKey(key) {
			writeError(w, http.StatusBadRequest, "invalid_idempotency_key",
				"Idempotency-Key 必须为 8..128 个可见 ASCII 字符", false)
			return
		}

		body, ok := readBody(w, r)
		if !ok {
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		scope := r.Method + " " + r.URL.Path
		rec := Record{
			ID:          uuid.NewString(),
			TenantID:    claims.TenantID,
			Scope:       scope,
			Key:         key,
			RequestHash: hashRequest(body),
			Status:      StatusInProgress,
			ExpiresAt:   m.now().Add(m.lease),
		}

		existing, created, err := m.store.Claim(r.Context(), rec)
		if err != nil {
			logx.WithContext(r.Context()).Errorf("幂等键占位失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误", false)
			return
		}
		if created {
			m.execute(w, r, rec, next)
			return
		}

		if existing.RequestHash != rec.RequestHash {
			logx.WithContext(r.Context()).Infof("幂等键参数不一致: tenant=%s scope=%s", claims.TenantID, scope)
			metrics.IdempotencyConflict()
			m.recordConflict(r, claims, scope, key)
			writeError(w, http.StatusConflict, "idempotency_key_reused", "幂等键已用于不同请求", false)
			return
		}
		if existing.Status != StatusCompleted {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusConflict, "idempotency_in_progress", "相同幂等键的请求正在处理", false)
			return
		}
		metrics.IdempotencyReplay()
		replay(w, existing)
	}
}

// execute 执行下游处理器并缓存响应，随后写回幂等记录再返回客户端。
func (m *Middleware) execute(w http.ResponseWriter, r *http.Request, rec Record, next http.HandlerFunc) {
	captured := newCaptureWriter()
	// captureWriter 使用独立 Header map，需把语言协商结果带入，否则下游处理器
	// 的错误提示仍为中文，而最终响应头声明为其它语言，造成契约不一致。
	for _, key := range []string{i18n.ContentLanguageHeader, i18n.VaryHeader} {
		if value := w.Header().Get(key); value != "" {
			captured.header.Set(key, value)
		}
	}
	func() {
		defer func() {
			if panicValue := recover(); panicValue != nil {
				// 处理函数 panic 时释放占位，允许客户端重试，随后继续向上抛出。
				m.release(rec.ID)
				panic(panicValue)
			}
		}()
		next(captured, r)
	}()

	status := captured.status
	if status == 0 {
		status = http.StatusOK
	}
	body := captured.body.Bytes()

	if status >= http.StatusInternalServerError {
		// 5xx 视为未完成：释放占位，客户端可用同一幂等键重试。
		m.release(rec.ID)
	} else if err := m.complete(rec.ID, status, captured.header.Get("Content-Type"), body); err != nil {
		// 结果写回失败时保留占位直到租约过期，避免立即重试造成重复副作用。
		logx.WithContext(r.Context()).Errorf("写回幂等结果失败: %v", err)
	}

	copyHeaders(w.Header(), captured.header)
	w.WriteHeader(status)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}

// complete 使用独立超时写回结果，避免客户端断连导致成功响应无法记录。
func (m *Middleware) complete(id string, status int, contentType string, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	return m.store.Complete(ctx, id, status, contentType, body, m.now().Add(m.retention))
}

func (m *Middleware) release(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	if err := m.store.Release(ctx, id); err != nil {
		logx.Errorf("释放幂等记录失败: %v", err)
	}
}

// recordConflict 记录幂等键被复用于不同请求的安全审计；失败只记运行日志。
func (m *Middleware) recordConflict(r *http.Request, claims *auth.Claims, scope, key string) {
	if m.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    audit.ActionIdempotencyConflict,
		Resource:  audit.ResourceIdempotency,
		Result:    audit.ResultFailure,
		Reason:    "scope:" + scope + " key:" + key,
		ClientIP:  requestClientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := m.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入幂等冲突审计失败: %v", err)
	}
}

// RunCleanup 周期性删除过期记录，直到上下文取消。启动时先清理一次。
func RunCleanup(ctx context.Context, store Store, interval time.Duration) {
	if store == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultCleanupInterval
	}
	cleanup := func() {
		removed, err := store.DeleteExpired(ctx, time.Now(), DefaultCleanupBatch)
		if err != nil {
			if ctx.Err() == nil {
				logx.Errorf("清理过期幂等记录失败: %v", err)
			}
			return
		}
		if removed > 0 {
			logx.Infof("清理过期幂等记录 %d 条", removed)
		}
	}
	cleanup()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			cleanup()
		}
	}
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过上限", false)
			return nil, false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "读取请求体失败", false)
		return nil, false
	}
	return body, true
}

func validKey(key string) bool {
	if len(key) < MinKeyLength || len(key) > MaxKeyLength {
		return false
	}
	for i := 0; i < len(key); i++ {
		ch := key[i]
		switch {
		case ch >= 'a' && ch <= 'z',
			ch >= 'A' && ch <= 'Z',
			ch >= '0' && ch <= '9',
			ch == '-', ch == '_', ch == '.', ch == ':':
		default:
			return false
		}
	}
	return true
}

// ValidKey 供不经过幂等中间件的流式接口（如文件上传）复用键长度与字符集校验。
func ValidKey(key string) bool { return validKey(key) }

func hashRequest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func replay(w http.ResponseWriter, rec *Record) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set(ReplayHeader, "true")
	if rec.ResponseContentType != "" {
		w.Header().Set("Content-Type", rec.ResponseContentType)
	}
	status := rec.ResponseStatus
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if len(rec.ResponseBody) > 0 {
		_, _ = w.Write(rec.ResponseBody)
	}
}

func copyHeaders(dst, src http.Header) {
	for name, values := range src {
		for _, value := range values {
			dst.Add(name, value)
		}
	}
}

// requestClientIP 只取直连地址，不信任可伪造的转发头。
func requestClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeError(w http.ResponseWriter, status int, code, message string, unauthorized bool) {
	localized := httpx.LocalizedMessage(w, message)
	if unauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	if httpx.ProblemDetailsEnabled() {
		_ = httpx.WriteProblem(w, status, httpx.NewProblem(status, code, localized))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":    code,
		"message": localized,
	})
}

// captureWriter 在内存中缓存下游响应，用于写回幂等记录后再发给客户端。
type captureWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newCaptureWriter() *captureWriter {
	return &captureWriter{header: make(http.Header)}
}

// Header 实现 http.ResponseWriter，返回捕获的响应头。
func (c *captureWriter) Header() http.Header { return c.header }

// WriteHeader 实现 http.ResponseWriter，只记录首次状态码。
func (c *captureWriter) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

// Write 实现 http.ResponseWriter，把响应体缓冲到内存供幂等快照写回。
func (c *captureWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(p)
}
