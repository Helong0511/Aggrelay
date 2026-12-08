package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"aggrelay/internal/auth"
)

type fixedVerifier struct {
	claims *auth.Claims
	err    error
}

func (f fixedVerifier) Verify(string, time.Time) (*auth.Claims, error) {
	return f.claims, f.err
}

func TestMeWithoutClaims(t *testing.T) {
	recorder := httptest.NewRecorder()
	Me(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))

	assertLoginError(t, recorder, http.StatusUnauthorized, "unauthorized")
}

func TestMeReturnsClaims(t *testing.T) {
	expires := time.Unix(1_700_003_600, 0)
	claims := &auth.Claims{
		TenantID: testTenantID,
		UserID:   "user-1",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
	handler := auth.RequireAuth(fixedVerifier{claims: claims})(Me)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer token")
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("应返回 200, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("响应必须禁止缓存, got %q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body["tenant_id"] != testTenantID || body["user_id"] != "user-1" {
		t.Fatalf("声明字段不匹配: %+v", body)
	}
	if body["expires_at"] != expires.UTC().Format(time.RFC3339) {
		t.Fatalf("expires_at 不匹配: %q", body["expires_at"])
	}
}

func TestMeWithPermissionsReturnsUploadLimit(t *testing.T) {
	claims := &auth.Claims{TenantID: testTenantID, UserID: "user-1"}
	handler := auth.RequireAuth(fixedVerifier{claims: claims})(
		MeWithPermissions(nil, 123456789))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer token")
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if body["max_upload_bytes"] != float64(123456789) {
		t.Fatalf("上传上限未注入 /auth/me: %+v", body)
	}
}

func TestMeRejectsInvalidToken(t *testing.T) {
	handler := auth.RequireAuth(fixedVerifier{err: errors.New("签名不匹配")})(Me)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer bad-token")
	recorder := httptest.NewRecorder()
	handler(recorder, request)

	assertLoginError(t, recorder, http.StatusUnauthorized, "unauthorized")
}
