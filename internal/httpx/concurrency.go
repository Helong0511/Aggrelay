package httpx

import (
	"aggrelay/internal/metrics"
	"net/http"
)

// serverBusyBody 表示进程内并发额度已满，提示客户端稍后重试。
const serverBusyBody = `{"code":"server_busy","message":"服务繁忙，请稍后重试"}` + "\n"

// LimitConcurrency 限制同时执行的请求数。超过上限立即返回 503 与 Retry-After，
// 不排队等待，避免过载时 goroutine、连接与数据库等待堆积。
// 所有使用同一中间件实例的路由共享一个额度池；maxInFlight 小于 1 时按 1 处理。
func LimitConcurrency(maxInFlight int) func(http.HandlerFunc) http.HandlerFunc {
	if maxInFlight < 1 {
		maxInFlight = 1
	}
	sem := make(chan struct{}, maxInFlight)
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			select {
			case sem <- struct{}{}:
				// 不论正常返回还是 panic 都释放额度，保证额度不会泄漏。
				defer func() { <-sem }()
				next(w, r)
			default:
				metrics.ConcurrencyRejected()
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(serverBusyBody))
			}
		}
	}
}
