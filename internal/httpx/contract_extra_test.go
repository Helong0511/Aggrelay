package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTraceContextMiddlewareReusesValidParent(t *testing.T) {
	const parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	var got TraceContext
	handler := TraceContextMiddleware(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		got, ok = TraceFromContext(r.Context())
		if !ok {
			t.Error("追踪上下文未注入")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.Background()))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(TraceParentHeader, parent)
	rec = httptest.NewRecorder()
	handler(rec, req)

	if got.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("未复用上游 trace-id: %s", got.TraceID)
	}
	if got.SpanID == "00f067aa0ba902b7" {
		t.Fatal("未为本跳生成新的 span-id")
	}
	if got.Flags != "01" {
		t.Fatalf("未继承采样标记: %s", got.Flags)
	}
	if rec.Header().Get(TraceParentHeader) != got.String() {
		t.Fatalf("响应头 traceparent 不一致: %s", rec.Header().Get(TraceParentHeader))
	}
	if TraceParentFromContext(context.Background()) != "" {
		t.Fatal("无追踪上下文时应返回空串")
	}
}

func TestTraceContextMiddlewareRejectsMalformedParent(t *testing.T) {
	invalid := []string{
		"",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01", // 全零 trace-id
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01", // 全零 parent-id
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7",    // 缺段
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", // 未来版本
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-zz", // 非法 flags
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra",
	}
	const upstreamTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	for _, raw := range invalid {
		var got TraceContext
		handler := TraceContextMiddleware(func(_ http.ResponseWriter, r *http.Request) {
			got, _ = TraceFromContext(r.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(TraceParentHeader, raw)
		handler(httptest.NewRecorder(), req)
		if got.TraceID == "" || got.SpanID == "" {
			t.Fatalf("非法头 %q 未生成新追踪链", raw)
		}
		if got.TraceID == upstreamTraceID {
			t.Fatalf("非法头 %q 被误当作合法上游", raw)
		}
		if len(got.TraceID) != 32 || len(got.SpanID) != 16 {
			t.Fatalf("生成的 ID 长度非法: %+v", got)
		}
	}
}

func TestTraceContextFlagsAndState(t *testing.T) {
	cases := map[string]string{"03": "01", "00": "00", "ff": "01", "02": "00"}
	for input, want := range cases {
		var got TraceContext
		handler := TraceContextMiddleware(func(_ http.ResponseWriter, r *http.Request) {
			got, _ = TraceFromContext(r.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(TraceParentHeader, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-"+input)
		handler(httptest.NewRecorder(), req)
		if got.Flags != want {
			t.Fatalf("flags %s 归一化错误: got %s want %s", input, got.Flags, want)
		}
	}

	var got TraceContext
	handler := TraceContextMiddleware(func(_ http.ResponseWriter, r *http.Request) {
		got, _ = TraceFromContext(r.Context())
	})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(TraceStateHeader, strings.Repeat("a", traceStateMaxBytes+100))
	handler(httptest.NewRecorder(), req)
	if got.TraceState != "" {
		t.Fatal("超长且无有效成员边界的 tracestate 应被丢弃")
	}
	short := "vendor=value,other=2"
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(TraceStateHeader, short)
	handler(httptest.NewRecorder(), req)
	if got.TraceState != short {
		t.Fatalf("合法 tracestate 未被透传: %s", got.TraceState)
	}
}

func TestDeprecationMiddleware(t *testing.T) {
	table := DeprecationTable{
		"GET /api/v1/legacy": {Deprecation: "@1735689600", Sunset: "Wed, 31 Dec 2025 23:59:59 GMT", Link: "</api/v2/items>; rel=\"successor-version\""},
	}
	handler := DeprecationMiddleware(table)(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/api/v1/legacy", nil))
	if rec.Header().Get(DeprecationHeader) == "" || rec.Header().Get(SunsetHeader) == "" || rec.Header().Get(LinkHeader) == "" {
		t.Fatal("命中弃用端点时缺少标准通知头")
	}

	rec = httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, "/api/v1/items", nil))
	if rec.Header().Get(DeprecationHeader) != "" || rec.Header().Get(SunsetHeader) != "" {
		t.Fatal("未命中端点不应输出弃用头")
	}

	noop := DeprecationMiddleware(nil)(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	rec = httptest.NewRecorder()
	noop(rec, httptest.NewRequest(http.MethodGet, "/api/v1/legacy", nil))
	if rec.Header().Get(DeprecationHeader) != "" {
		t.Fatal("空表不应产生任何头")
	}
}

func TestProblemDetailsToggleAndWrite(t *testing.T) {
	original := ProblemDetailsEnabled()
	defer SetProblemDetailsEnabled(original)

	SetProblemDetailsEnabled(false)
	if ProblemDetailsEnabled() {
		t.Fatal("默认应为关闭")
	}
	SetProblemDetailsEnabled(true)
	rec := httptest.NewRecorder()
	if err := WriteProblem(rec, http.StatusTeapot, NewProblem(http.StatusOK, "invalid_request", "参数不合法")); err != nil {
		t.Fatalf("WriteProblem 失败: %v", err)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Fatalf("Content-Type 错误: %s", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("问题详情必须 no-store: %s", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应体不是 JSON: %v", err)
	}
	// status 成员必须由实际状态码覆盖，禁止信任调用方。
	if body["status"] != float64(http.StatusTeapot) {
		t.Fatalf("status 未与真实响应码对齐: %v", body["status"])
	}
	for _, key := range []string{"type", "title", "detail", "code", "message"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("缺少成员 %s", key)
		}
	}
}

func TestDecodeBodyPolicy(t *testing.T) {
	original := StrictJSONEnabled()
	defer SetStrictJSONEnabled(original)

	type payload struct {
		Name string `json:"name"`
	}
	newRequest := func(body string) *http.Request {
		return httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	}

	SetStrictJSONEnabled(false)
	var loose payload
	if err := DecodeBody(httptest.NewRecorder(), newRequest(`{"name":"a","extra":1}`), 1024, &loose); err != nil {
		t.Fatalf("宽松模式不应拒绝未知字段: %v", err)
	}
	var loose2 payload
	if err := DecodeBody(httptest.NewRecorder(), newRequest(`{"name":"a"} trailing`), 1024, &loose2); err != nil {
		t.Fatalf("宽松模式应忽略尾随数据（与存量行为一致）: %v", err)
	}

	SetStrictJSONEnabled(true)
	var strict payload
	err := DecodeBody(httptest.NewRecorder(), newRequest(`{"name":"a","extra":1}`), 1024, &strict)
	if !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("严格模式应拒绝未知字段: %v", err)
	}
	err = DecodeBody(httptest.NewRecorder(), newRequest(`{"name":"a"} {"x":1}`), 1024, &strict)
	if !errors.Is(err, ErrTrailingData) {
		t.Fatalf("严格模式应拒绝尾随数据: %v", err)
	}
	err = DecodeBody(httptest.NewRecorder(), newRequest(``), 1024, &strict)
	if !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("严格模式应区分空体: %v", err)
	}
	// 必须是「合法开头但超长」的 JSON，才能触发 MaxBytesError 而非语法错误。
	oversized := `{"name":"` + strings.Repeat("a", 2048) + `"}`
	err = DecodeBody(httptest.NewRecorder(), newRequest(oversized), 16, &strict)
	var maxErr *http.MaxBytesError
	if !errors.Is(err, ErrBodyTooLarge) || !errors.As(err, &maxErr) {
		t.Fatalf("严格模式超限时须保留 MaxBytesError 以维持 413 映射: %v", err)
	}
}

func TestDetachedFromKeepsValuesOnCancel(t *testing.T) {
	type key string
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), key("request-id"), "req-1"))
	detached, done := DetachedFrom(parent, 50*time.Millisecond)
	defer done()
	cancel()
	if detached.Err() != nil {
		t.Fatal("上游取消不应立即取消分离上下文")
	}
	if got := detached.Value(key("request-id")); got != "req-1" {
		t.Fatalf("请求作用域值丢失: %v", got)
	}
	<-detached.Done()
	if !errors.Is(detached.Err(), context.DeadlineExceeded) {
		t.Fatalf("独立超时应生效: %v", detached.Err())
	}
	if _, cancel2 := DetachedContext(nil, 0); cancel2 == nil {
		t.Fatal("nil 请求也应返回 cancel")
	} else {
		cancel2()
	}
}
