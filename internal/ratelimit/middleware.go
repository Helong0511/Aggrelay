package ratelimit

import (
	"aggrelay/internal/audit"
	"aggrelay/internal/httpx"
	"aggrelay/internal/metrics"
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// tooManyRequestsBody 与 api 层的错误结构保持一致。
const tooManyRequestsBody = `{"code":"too_many_requests","message":"请求过于频繁，请稍后重试"}` + "\n"

// unavailableBody 表示限流判定自身不可用，采用失败关闭策略。
const unavailableBody = `{"code":"rate_limiter_unavailable","message":"限流服务暂不可用"}` + "\n"

// KeyFunc 从请求中提取限流 key。
type KeyFunc func(*http.Request) string

// Allowance 抽象限流判定，进程内与 Redis 实现均满足该接口。
type Allowance interface {
	AllowContext(ctx context.Context, key string) (bool, error)
}

// Middleware 在超限时返回 429 与 Retry-After，不执行后续处理器。
// 判定本身失败时返回 503，避免在保护失效时放行未知流量。
func Middleware(l Allowance, keyFn KeyFunc) func(http.HandlerFunc) http.HandlerFunc {
	return MiddlewareWithEvents(l, keyFn, nil)
}

// MiddlewareWithEvents 在限流拒绝时写安全事件。recorder 为空时不写事件。
func MiddlewareWithEvents(l Allowance, keyFn KeyFunc, recorder audit.SecurityRecorder) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			allowed, err := l.AllowContext(r.Context(), keyFn(r))
			if err != nil {
				logx.WithContext(r.Context()).Errorf("限流判定失败: %v", err)
				metrics.RateLimitUnavailable()
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(unavailableBody))
				return
			}
			if !allowed {
				metrics.RateLimitRejected()
				recordRateLimited(r, recorder)
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(tooManyRequestsBody))
				return
			}
			next(w, r)
		}
	}
}

// recordRateLimited 同步写限流拒绝安全事件；失败只记运行日志，不改变 429 响应。
func recordRateLimited(r *http.Request, recorder audit.SecurityRecorder) {
	if recorder == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.SecurityEvent{
		EventType: audit.EventRateLimit,
		Method:    r.Method,
		Route:     r.URL.Path,
		Reason:    "rate_limit_exceeded",
		ClientIP:  httpx.RemoteIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := recorder.RecordSecurity(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入限流安全事件失败: %v", err)
	}
}

// IdentityKey 构造登录身份限流键：租户标识 + 归一化用户名。
// 用户不存在时仍按提交的用户名计次，避免枚举差异。
func IdentityKey(tenantID, username string) string {
	return strings.TrimSpace(tenantID) + ":" + strings.TrimSpace(username)
}

// ClientKey 返回客户端地址。仅当直连地址为回环地址时才信任 Nginx 写入的
// X-Real-IP，且该值必须是合法 IP，避免伪造转发头绕过限流。
func ClientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		if forwarded := strings.TrimSpace(r.Header.Get("X-Real-IP")); forwarded != "" {
			if realIP := net.ParseIP(forwarded); realIP != nil {
				return realIP.String()
			}
		}
	}
	return host
}
