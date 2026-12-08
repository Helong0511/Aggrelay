// Package httpx 提供健康检查处理器和基础 HTTP 中间件。
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

const requestIDHeader = "X-Request-Id"

// permissionsPolicy 与 Nginx 静态资源入口的 Permissions-Policy 保持逐字一致。
// unload=() 对齐 Chrome 115 起对 unload 事件的弃用方向：unload 与 bfcache 不兼容，
// 在移动端浏览器上尤其不可靠，项目生命周期逻辑统一使用 pagehide / visibilitychange。
const permissionsPolicy = "unload=(), geolocation=(), camera=(), microphone=(), usb=(), payment=()"

type contextKey string

const requestIDKey contextKey = "requestID"

// Checker 表示一项依赖健康检查。
type Checker interface {
	Name() string
	Required() bool
	Check(ctx context.Context) error
}

type checkResult struct {
	Name      string `json:"name"`
	Required  bool   `json:"required"`
	Status    string `json:"status"`
	LatencyMs int64  `json:"latencyMs"`
}

// Healthz 返回进程存活状态，不检查外部依赖。
func Healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Readyz 检查依赖状态。必需依赖失败返回 503，可选依赖失败仅标记降级。
func Readyz(checkers ...Checker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		results := make([]checkResult, 0, len(checkers))
		ready := true
		for _, checker := range checkers {
			start := time.Now()
			err := checker.Check(ctx)
			result := checkResult{
				Name:      checker.Name(),
				Required:  checker.Required(),
				Status:    "ok",
				LatencyMs: time.Since(start).Milliseconds(),
			}
			if err != nil {
				// 依赖错误原文只记运行日志，不回写响应，避免公网探测拿到内部细节。
				logx.WithContext(ctx).Errorf("就绪检查失败: name=%s required=%v err=%v",
					checker.Name(), checker.Required(), err)
				if checker.Required() {
					result.Status = "error"
					ready = false
				} else {
					result.Status = "degraded"
				}
			}
			results = append(results, result)
		}

		status := http.StatusOK
		state := "ok"
		if !ready {
			status = http.StatusServiceUnavailable
			state = "unavailable"
		}
		writeJSON(w, status, map[string]any{"status": state, "checks": results})
	}
}

// RequestID 复用合法请求 ID，否则生成新值，并写入响应头与上下文。
func RequestID(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if !validRequestID(id) {
			id = newRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		next(w, r.WithContext(context.WithValue(r.Context(), requestIDKey, id)))
	}
}

// SecurityHeaders 设置基础安全响应头。
func SecurityHeaders(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cache-Control", "no-store")
		header.Set("Permissions-Policy", permissionsPolicy)
		next(w, r)
	}
}

// PrivateNetworkOnly 仅允许回环、RFC1918/IPv6 ULA 与链路本地来源访问。
// RemoteAddr 由 HTTP 服务端填写，不信任 X-Forwarded-For；拒绝时返回 404 隐藏端点。
func PrivateNetworkOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		ip := net.ParseIP(host)
		if ip == nil || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	}
}

// RequestIDFromContext 返回当前请求 ID。
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

// RemoteIP 只取直连地址，不信任可伪造的转发头，供审计与安全事件使用。
func RemoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, ch := range id {
		switch {
		case ch >= 'a' && ch <= 'z',
			ch >= 'A' && ch <= 'Z',
			ch >= '0' && ch <= '9',
			ch == '-', ch == '_':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return time.Now().UTC().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(buf[:])
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
