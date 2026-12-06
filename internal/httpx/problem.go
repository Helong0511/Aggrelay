package httpx

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
)

const problemContentType = "application/problem+json"

// problemDetailsEnabled 是 B-01 的灰度开关：false（默认）保持 {code,message} 契约，
// true 时错误响应改用 RFC 9457 application/problem+json，并保留 code/message 扩展成员。
// 由应用装配层按 Config.API.ProblemDetails 设置，不在请求路径上协商，避免响应头污染。
var problemDetailsEnabled atomic.Bool

// SetProblemDetailsEnabled 切换错误响应格式，供启动装配与测试使用。
func SetProblemDetailsEnabled(enabled bool) { problemDetailsEnabled.Store(enabled) }

// ProblemDetailsEnabled 返回当前是否启用 RFC 9457 错误响应。
func ProblemDetailsEnabled() bool { return problemDetailsEnabled.Load() }

// Problem 表示 RFC 9457《Problem Details for HTTP APIs》定义的问题详情对象。
//
// 五个标准成员均为可选：type 是问题类型的 URI 主标识符（缺省视为 about:blank），
// status 必须与真实响应码一致，title 是同一类型下稳定的简短摘要，detail 是本次
// 错误的具体说明（客户端不应解析），instance 标识本次发生的 URI 引用。
// 本母版保留 code / message / errors 三个扩展成员，用于兼容现有客户端；
// 按 RFC 9457，客户端必须忽略无法识别的扩展成员。
type Problem struct {
	Type     string `json:"type,omitempty"`
	Status   int    `json:"status,omitempty"`
	Title    string `json:"title,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`

	Code    string       `json:"code,omitempty"`
	Message string       `json:"message,omitempty"`
	Errors  []FieldError `json:"errors,omitempty"`
}

// FieldError 描述单个字段级校验错误，是 Problem 的扩展成员元素。
// Pointer 使用 JSON Pointer 风格的位置描述，便于客户端定位出错字段。
type FieldError struct {
	Detail  string `json:"detail"`
	Pointer string `json:"pointer"`
}

// NewProblem 由现有的稳定错误码与用户消息构造兼容格式的问题详情。
// 迁移期间客户端既能继续读取 code / message，也能逐步切换到标准成员。
func NewProblem(status int, code, message string) Problem {
	return Problem{
		Type:    "about:blank",
		Status:  status,
		Title:   http.StatusText(status),
		Detail:  message,
		Code:    code,
		Message: message,
	}
}

// WriteProblem 以 RFC 9457 媒体类型写出问题详情，并强制 status 成员与真实状态码一致。
//
// 错误响应必须带 Cache-Control: no-store：部分反向代理只识别 application/json，
// 可能把 problem+json 当作陌生类型缓存，导致后续请求拿到错误的成功响应。
// 返回的 error 仅表示响应体编码失败，此时响应头已写出，调用方只应记录日志。
func WriteProblem(w http.ResponseWriter, status int, problem Problem) error {
	if problem.Type == "" {
		problem.Type = "about:blank"
	}
	// RFC 9457 要求生成方的 status 成员与实际 HTTP 状态码一致，禁止信任调用方传入值。
	problem.Status = status
	if problem.Title == "" {
		problem.Title = http.StatusText(status)
	}

	header := w.Header()
	header.Set("Content-Type", problemContentType)
	header.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(problem)
}
