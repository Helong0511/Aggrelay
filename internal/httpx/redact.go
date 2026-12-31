package httpx

import "net/http"

// redactedHeaderValue 是敏感请求头在日志中的统一占位符。
const redactedHeaderValue = "<redacted>"

// sensitiveHeaders 是禁止出现在 HTTP 错误日志中的请求头。
// go-zero 的 LogHandler 在 5xx 时会对整个请求执行 DumpRequest(r, true)，
// 默认会把 Authorization 中的 JWT、Cookie 与 API Key 原样写入 error 日志。
var sensitiveHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"Cookie",
	"X-Api-Key",
	"X-Auth-Token",
}

// RedactSensitiveHeaders 在请求处理完成后脱敏共享请求头。
//
// net/http 的 Request.WithContext 是浅拷贝，Header 与原始请求共用同一个 map；
// go-zero LogHandler 位于本中间件外层并在 next 返回后才 dump 请求，因此这里
// 的修改能覆盖 5xx 日志，同时不影响认证等内层中间件读取原始凭据。
// 使用 defer 保证 panic 路径（由外层 RecoverHandler 兜底为 500）同样脱敏。
// 必须在 server.Use 链的最前面注册，使其最先执行、最后收尾。
func RedactSensitiveHeaders(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		defer redactHeaders(r)
		next(w, r)
	}
}

func redactHeaders(r *http.Request) {
	if r == nil || r.Header == nil {
		return
	}
	for _, name := range sensitiveHeaders {
		if r.Header.Get(name) != "" {
			r.Header.Set(name, redactedHeaderValue)
		}
	}
}
