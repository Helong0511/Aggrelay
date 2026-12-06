package api

import (
	"encoding/json"
	"net/http"

	"aggrelay/internal/httpx"
)

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError 保持 {code,message} 契约与函数签名不变。
// message 按当前请求语言从消息目录取译文：Content-Language 由 LanguageMiddleware 写入，
// 未经过中间件（如单元测试直接调用）时恒等返回中文源文案，因此存量行为完全等价。
func writeError(w http.ResponseWriter, status int, code, message string) {
	localized := httpx.LocalizedMessage(w, message)
	// B-01 灰度：默认仍输出 {code,message}；Config.API.ProblemDetails=true 时切换为
	// RFC 9457 格式，且保留 code/message 扩展成员，客户端可平滑过渡。
	if httpx.ProblemDetailsEnabled() {
		_ = httpx.WriteProblem(w, status, httpx.NewProblem(status, code, localized))
		return
	}
	writeJSON(w, status, map[string]string{
		"code":    code,
		"message": localized,
	})
}
