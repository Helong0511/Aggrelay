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
