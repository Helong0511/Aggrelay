package httpx

import (
	"context"
	"net/http"
	"time"
)

// defaultDetachedTimeout 是请求后收尾工作的默认独立超时，与现有审计写入保持一致。
const defaultDetachedTimeout = 2 * time.Second

// DetachedFrom 从任意上游上下文派生「不受取消影响、但保留其全部值」的独立超时上下文。
//
// 用于请求返回后的审计写入、安全事件与异步投递等收尾工作。Go 官方规则要求
// 从上游派生上下文而非用 context.Background() 重置：后者会丢弃 RequestID、
// 追踪标识等请求作用域值。context.WithoutCancel 保留这些值但断开取消信号，
// 再叠加 WithTimeout 限定收尾工作的最长耗时。
//
// 调用方必须 defer cancel()；timeout 小于等于 0 时使用默认 2 秒预算；ctx 为 nil 时
// 退化为 Background（仅用于无请求作用域的调用方，不应出现在请求处理链路中）。
func DetachedFrom(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		timeout = defaultDetachedTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

// DetachedContext 是 DetachedFrom 的 HTTP 请求版本，直接取 r.Context() 作为上游。
// r 为 nil 时退化为 Background，避免调用方因空请求而 panic。
func DetachedContext(r *http.Request, timeout time.Duration) (context.Context, context.CancelFunc) {
	if r == nil {
		return DetachedFrom(nil, timeout)
	}
	return DetachedFrom(r.Context(), timeout)
}

// DetachedAuditContext 为请求后收尾工作提供统一的 2 秒独立超时上下文。
// 调用方需自行 defer cancel()；需要不同预算时仍可调用 DetachedContext 显式覆盖。
func DetachedAuditContext(r *http.Request) (context.Context, context.CancelFunc) {
	return DetachedContext(r, defaultDetachedTimeout)
}
