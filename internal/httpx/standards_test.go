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

type strictSample struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

func strictRequest(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/strict", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestDecodeStrictValid(t *testing.T) {
	r := strictRequest(`{"name":"alice","age":30}`)
	var got strictSample
	if err := DecodeStrict(httptest.NewRecorder(), r, 1024, &got); err != nil {
		t.Fatalf("合法请求体应解码成功: %v", err)
	}
	if got.Name != "alice" || got.Age != 30 {
		t.Fatalf("解码结果不符: %+v", got)
	}
}

func TestDecodeStrictRejectsUnknownFields(t *testing.T) {
	r := strictRequest(`{"name":"alice","age":30,"is_admin":true}`)
	var got strictSample
	if err := DecodeStrict(httptest.NewRecorder(), r, 1024, &got); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("未知字段必须拒绝，实际: %v", err)
	}
}

func TestDecodeStrictRejectsEmptyBody(t *testing.T) {
	r := strictRequest("")
	var got strictSample
	if err := DecodeStrict(httptest.NewRecorder(), r, 1024, &got); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("空体必须单独区分，实际: %v", err)
	}
}

func TestDecodeStrictRejectsTrailingData(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{name: "第二个 JSON 值", body: `{"name":"alice"} {"name":"bob"}`, want: ErrTrailingData},
		{name: "尾随垃圾", body: `{"name":"alice"} garbage`, want: ErrInvalidJSON},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := strictRequest(tc.body)
			var got strictSample
			if err := DecodeStrict(httptest.NewRecorder(), r, 1024, &got); !errors.Is(err, tc.want) {
				t.Fatalf("期望 %v，实际 %v", tc.want, err)
			}
		})
	}
}

func TestDecodeStrictRejectsOversizedBody(t *testing.T) {
	r := strictRequest(`{"name":"alice","age":30}`)
	var got strictSample
	if err := DecodeStrict(httptest.NewRecorder(), r, 8, &got); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("超限必须返回 ErrBodyTooLarge，实际: %v", err)
	}
}

func TestDecodeStrictValidatesArguments(t *testing.T) {
	var got strictSample
	if err := DecodeStrict(httptest.NewRecorder(), strictRequest(`{}`), 0, &got); err == nil {
		t.Fatal("maxBytes 必须大于 0")
	}
	if err := DecodeStrict(httptest.NewRecorder(), strictRequest(`{}`), 1024, nil); err == nil {
		t.Fatal("dst 不能为 nil")
	}
	empty := &http.Request{}
	if err := DecodeStrict(httptest.NewRecorder(), empty, 1024, &got); !errors.Is(err, ErrEmptyBody) {
		t.Fatalf("nil Body 应视为空体，实际: %v", err)
	}
}

func TestWriteProblemHeadersAndMembers(t *testing.T) {
	problem := NewProblem(http.StatusBadRequest, "invalid_request", "请求参数不合法")
	problem.Status = 999 // 调用方传错时必须被真实状态码覆盖
	problem.Instance = "/api/v1/strict#body"
	problem.Errors = []FieldError{{Detail: "不能为空", Pointer: "/name"}}

	rec := httptest.NewRecorder()
	if err := WriteProblem(rec, http.StatusBadRequest, problem); err != nil {
		t.Fatalf("写出失败: %v", err)
	}
	if got := rec.Header().Get("Content-Type"); got != problemContentType {
		t.Fatalf("Content-Type 应为 %q，实际 %q", problemContentType, got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("错误响应必须 no-store，实际 %q", got)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("状态码不符: %d", rec.Code)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v", err)
	}
	if body["status"] != float64(http.StatusBadRequest) {
		t.Fatalf("status 成员必须与真实响应码一致: %v", body["status"])
	}
	if body["type"] != "about:blank" || body["title"] != "Bad Request" {
		t.Fatalf("标准成员缺失: %v", body)
	}
	// 兼容扩展必须保留，供存量客户端继续按 code 分支。
	if body["code"] != "invalid_request" || body["message"] != "请求参数不合法" {
		t.Fatalf("兼容扩展缺失: %v", body)
	}
	if _, ok := body["errors"].([]any); !ok {
		t.Fatalf("字段级错误扩展缺失: %v", body)
	}
}

func TestWriteProblemTypeDefault(t *testing.T) {
	rec := httptest.NewRecorder()
	if err := WriteProblem(rec, http.StatusConflict, Problem{Detail: "冲突"}); err != nil {
		t.Fatalf("写出失败: %v", err)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["type"] != "about:blank" || body["title"] != "Conflict" {
		t.Fatalf("缺省值填充不符: %v", body)
	}
}

func TestDetachedContextKeepsValuesAfterCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.WithValue(context.Background(), requestIDKey, "req-123"))
	r := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(parent)

	ctx, cancel := DetachedContext(r, 50*time.Millisecond)
	defer cancel()
	cancelParent() // 模拟客户端断开

	if ctx.Err() != nil {
		t.Fatalf("请求取消不应传导到收尾上下文: %v", ctx.Err())
	}
	if got := ctx.Value(requestIDKey); got != "req-123" {
		t.Fatalf("请求作用域值必须保留，实际 %v", got)
	}
	select {
	case <-ctx.Done():
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatalf("收尾超时应为 DeadlineExceeded，实际 %v", ctx.Err())
		}
	case <-time.After(time.Second):
		t.Fatal("收尾上下文未在预期时间内超时")
	}
}

func TestDetachedContextDefaultAndNilRequest(t *testing.T) {
	ctx, cancel := DetachedContext(nil, 0)
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("未提供请求时也必须附加独立超时")
	}
	remaining := time.Until(deadline)
	if remaining <= time.Second || remaining > 3*time.Second {
		t.Fatalf("默认超时不符: %v", remaining)
	}
}
