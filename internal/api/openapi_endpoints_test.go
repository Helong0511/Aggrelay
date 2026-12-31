package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aggrelay/internal/apiregistry"
	"aggrelay/internal/coreversion"
)

func TestEchoOpenHandlerReturnsPayload(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"hello":"world"}`))
	ep := apiregistry.Endpoint{EndpointKey: "echo-demo", HandlerKey: "system.echo"}
	if err := EchoOpenHandler(rec, req, ep); err != nil {
		t.Fatalf("EchoOpenHandler: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["status"] != "ok" || body["endpoint"] != "echo-demo" {
		t.Fatalf("unexpected body: %#v", body)
	}
}

func TestPingOpenHandler(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ep := apiregistry.Endpoint{EndpointKey: "ping", HandlerKey: "system.ping"}
	if err := PingOpenHandler(rec, req, ep); err != nil {
		t.Fatalf("PingOpenHandler: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["pong"] != true || body["status"] != "ok" {
		t.Fatalf("unexpected body: %#v", body)
	}
}

func TestVersionOpenHandler(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ep := apiregistry.Endpoint{EndpointKey: "version", HandlerKey: "system.version"}
	if err := VersionOpenHandler(rec, req, ep); err != nil {
		t.Fatalf("VersionOpenHandler: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["core_version"] != coreversion.Core || body["product"] != coreversion.Product {
		t.Fatalf("unexpected body: %#v", body)
	}
	if body["codename"] != coreversion.Codename {
		t.Fatalf("codename missing: %#v", body)
	}
}

func TestEchoOpenHandlerStrictParsing(t *testing.T) {
	t.Parallel()
	ep := apiregistry.Endpoint{EndpointKey: "echo-demo", HandlerKey: "system.echo"}
	cases := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "合法数组回显", body: `[1,2,3]`, wantStatus: http.StatusOK},
		{name: "非法 JSON 被拒绝", body: `{broken`, wantStatus: http.StatusBadRequest},
		{name: "空请求体被拒绝", body: ``, wantStatus: http.StatusBadRequest},
		{name: "尾随 JSON 被拒绝", body: `{"a":1} {"b":2}`, wantStatus: http.StatusBadRequest},
		{name: "尾随非 JSON 被拒绝", body: `true trailing`, wantStatus: http.StatusBadRequest},
		{name: "超限请求体被拒绝", body: `{"pad":"` + strings.Repeat("a", maxOpenAPIBody) + `"}`, wantStatus: http.StatusRequestEntityTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			if err := EchoOpenHandler(rec, req, ep); err != nil {
				t.Fatalf("处理器返回错误: %v", err)
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("状态码 = %d, want %d, body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestEchoOpenHandlerResponseAmplificationLimit(t *testing.T) {
	t.Parallel()
	ep := apiregistry.Endpoint{EndpointKey: "echo-demo", HandlerKey: "system.echo"}
	// 控制字符会被 JSON 转义为 6 字节，构造一个响应超过 maxEchoResponseBytes 的请求体。
	body := `{"pad":"` + strings.Repeat(`\u0001`, maxEchoResponseBytes/4) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	if err := EchoOpenHandler(rec, req, ep); err != nil {
		t.Fatalf("处理器返回错误: %v", err)
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("应拒绝放大响应，状态码 = %d, 响应长度 = %d", rec.Code, rec.Body.Len())
	}
}
