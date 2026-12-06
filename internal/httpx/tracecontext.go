// Package httpx 的 W3C Trace Context 支持。
//
// 实现 W3C Trace Context Level 1（Recommendation）的 traceparent 解析、续接与传播：
// 服务端复用合法上游 trace-id，为本次处理生成新的 parent-id（span-id），继承采样标记，
// 并把结果写入响应头与请求上下文，供日志、审计与下游调用关联。
// tracestate 按规范限制长度后透传，不解析其内容（内容由厂商自定义）。
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

const (
	// TraceParentHeader 是 W3C Trace Context 的追踪上下文头。
	TraceParentHeader = "traceparent"
	// TraceStateHeader 是 W3C Trace Context 的厂商扩展状态头。
	TraceStateHeader = "tracestate"
	// traceStateMaxBytes 遵循 W3C 规范对 tracestate 的总长度上限（512 字符）。
	traceStateMaxBytes = 512

	traceParentVersion = "00"
	traceIDHexBytes    = 16
	parentIDHexBytes   = 8
)

type traceContextKey string

const traceContextValueKey traceContextKey = "w3cTraceContext"

// TraceContext 描述一次请求在当前服务内的追踪标识。
// TraceID 为 32 位小写十六进制，SpanID 为 16 位，Flags 为 2 位。
type TraceContext struct {
	TraceID    string
	SpanID     string
	Flags      string
	TraceState string
}

// String 返回可写入 traceparent 头的标准格式：00-traceid-spanid-flags。
func (tc TraceContext) String() string {
	return traceParentVersion + "-" + tc.TraceID + "-" + tc.SpanID + "-" + tc.Flags
}

// TraceFromContext 返回当前请求上下文中的追踪标识。未经中间件时返回 false。
func TraceFromContext(ctx context.Context) (TraceContext, bool) {
	tc, ok := ctx.Value(traceContextValueKey).(TraceContext)
	return tc, ok
}

// TraceParentFromContext 返回可直接向下游传播的 traceparent 值；无上下文时返回空串。
func TraceParentFromContext(ctx context.Context) string {
	if tc, ok := TraceFromContext(ctx); ok {
		return tc.String()
	}
	return ""
}

// TraceContextMiddleware 解析上游 traceparent、续接追踪链并回写响应头。
// 非法或缺失的上游头一律新建追踪链，绝不把不可信内容透传给下游。
func TraceContextMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tc := parseTraceParent(r.Header.Get(TraceParentHeader))
		tc.TraceState = clampTraceState(r.Header.Get(TraceStateHeader))
		w.Header().Set(TraceParentHeader, tc.String())
		if tc.TraceState != "" {
			w.Header().Set(TraceStateHeader, tc.TraceState)
		}
		next(w, r.WithContext(context.WithValue(r.Context(), traceContextValueKey, tc)))
	}
}

// parseTraceParent 严格校验 version / trace-id / parent-id / flags 四段。
// 未来版本的 traceparent 按 W3C 规范不做猜测性解析，直接新建追踪链。
func parseTraceParent(raw string) TraceContext {
	if raw == "" {
		return newTraceContext("00")
	}
	parts := strings.Split(raw, "-")
	// version 00 必须恰好四段；多出的段属于未来版本，按规范不做猜测性解析。
	if len(parts) != 4 || parts[0] != traceParentVersion {
		return newTraceContext("00")
	}
	traceID, parentID, flags := parts[1], parts[2], parts[3]
	if !validHex(traceID, traceIDHexBytes*2) || !validHex(parentID, parentIDHexBytes*2) {
		return newTraceContext("00")
	}
	if !validHex(flags, 2) {
		return newTraceContext("00")
	}
	if traceID == strings.Repeat("0", traceIDHexBytes*2) ||
		parentID == strings.Repeat("0", parentIDHexBytes*2) {
		return newTraceContext("00")
	}
	return TraceContext{
		TraceID: strings.ToLower(traceID),
		SpanID:  randomHex(parentIDHexBytes),
		// 只保留最低位的 sampled 标记，避免透传上游保留位。
		Flags: flagsNormalize(flags),
	}
}

func flagsNormalize(flags string) string {
	// W3C 规定最低位为 sampled；其余保留位必须置零后再传播。
	value, err := strconv.ParseUint(flags, 16, 8)
	if err != nil {
		return "00"
	}
	if value&0x01 == 1 {
		return "01"
	}
	return "00"
}

func newTraceContext(flags string) TraceContext {
	return TraceContext{
		TraceID: randomHex(traceIDHexBytes),
		SpanID:  randomHex(parentIDHexBytes),
		Flags:   flags,
	}
}

func randomHex(byteCount int) string {
	buf := make([]byte, byteCount)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand 失败属于极端异常；用全 F 占位而非全 0，避免生成非法的全零 ID。
		return strings.Repeat("f", byteCount*2)
	}
	return hex.EncodeToString(buf)
}

func validHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, ch := range value {
		switch {
		case ch >= '0' && ch <= '9', ch >= 'a' && ch <= 'f', ch >= 'A' && ch <= 'F':
		default:
			return false
		}
	}
	return true
}

func clampTraceState(raw string) string {
	if len(raw) <= traceStateMaxBytes {
		return raw
	}
	// 超长时按逗号边界截断到不完整的最后一个成员之前，避免产出非法 tracestate。
	cut := strings.LastIndex(raw[:traceStateMaxBytes], ",")
	if cut <= 0 {
		return ""
	}
	return raw[:cut]
}
