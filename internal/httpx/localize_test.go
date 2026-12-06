package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"aggrelay/internal/i18n"
)

func TestLanguageMiddlewareHeaders(t *testing.T) {
	mw := LanguageMiddleware(LanguageOptions{Default: "zh-CN", Supported: []string{"zh-CN", "en"}})
	cases := []struct {
		name   string
		accept string
		url    string
		header string
		cookie string
		want   string
	}{
		{"默认中文", "", "/api/v1/x", "", "", "zh-CN"},
		{"Accept-Language 英文", "en-US,en;q=0.9", "/api/v1/x", "", "", "en"},
		{"查询参数覆盖请求头", "zh-CN", "/api/v1/x?lang=en", "", "", "en"},
		{"请求头覆盖 Accept-Language", "zh-CN", "/api/v1/x", "en", "", "en"},
		{"Cookie 覆盖 Accept-Language", "zh-CN", "/api/v1/x", "", "aggrelay_lang=en", "en"},
		{"非法显式值忽略", "en", "/api/v1/x?lang=!!", "", "", "en"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, tc.url, nil)
			if tc.accept != "" {
				r.Header.Set("Accept-Language", tc.accept)
			}
			if tc.header != "" {
				r.Header.Set(i18n.HeaderOverride, tc.header)
			}
			if tc.cookie != "" {
				r.AddCookie(&http.Cookie{Name: i18n.CookieName, Value: "en"})
			}
			w := httptest.NewRecorder()
			mw(func(w http.ResponseWriter, _ *http.Request) {
				if got := LanguageOf(w); got != tc.want {
					t.Errorf("LanguageOf = %q, want %q", got, tc.want)
				}
			})(w, r)
			if got := w.Header().Get(i18n.ContentLanguageHeader); got != tc.want {
				t.Errorf("Content-Language = %q, want %q", got, tc.want)
			}
			if got := w.Header().Get(i18n.VaryHeader); got != i18n.AcceptLanguageValue {
				t.Errorf("Vary = %q, 必须包含 Accept-Language", got)
			}
		})
	}
}

func TestLocalizedMessage(t *testing.T) {
	// 未经过中间件：恒等回退，保证存量单元测试与默认响应完全一致。
	w := httptest.NewRecorder()
	if got := LocalizedMessage(w, "内部错误"); got != "内部错误" {
		t.Errorf("无语言头时应恒等回退，得到 %q", got)
	}
	// 英文请求：错误提示切换为英文。
	w.Header().Set(i18n.ContentLanguageHeader, "en")
	if got := LocalizedMessage(w, "内部错误"); got != "Internal server error" {
		t.Errorf("英文译文错误: %q", got)
	}
	// 中文请求：与源文案一致。
	w.Header().Set(i18n.ContentLanguageHeader, "zh-CN")
	if got := LocalizedMessage(w, "内部错误"); got != "内部错误" {
		t.Errorf("中文响应被改写: %q", got)
	}
}

func TestLanguageMiddlewareEndToEndErrorBody(t *testing.T) {
	mw := LanguageMiddleware(LanguageOptions{Default: "zh-CN", Supported: []string{"zh-CN", "en"}})
	handler := mw(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"code": "invalid_request", "message": LocalizedMessage(w, "请求体不是合法 JSON"),
		})
	})
	r := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	w := httptest.NewRecorder()
	handler(w, r)
	var body map[string]string
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["message"] != "Request body is not valid JSON" {
		t.Errorf("错误体未本地化: %q", body["message"])
	}
	if body["code"] != "invalid_request" {
		t.Errorf("错误码不应随语言变化: %q", body["code"])
	}
}

func TestAddVary(t *testing.T) {
	h := http.Header{}
	h.Set(i18n.VaryHeader, "Accept-Encoding, Origin")
	AddVary(h, i18n.AcceptLanguageValue, "Origin", "accept-language")
	got := h.Get(i18n.VaryHeader)
	if got != "Accept-Encoding, Origin, Accept-Language" {
		t.Errorf("Vary 去重或追加错误: %q", got)
	}
}

func TestLanguageMiddlewareZeroOptions(t *testing.T) {
	// 未配置时必须使用缺省值，且不得设置非法响应头。
	mw := LanguageMiddleware(LanguageOptions{})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	mw(func(http.ResponseWriter, *http.Request) {})(w, r)
	if got := w.Header().Get(i18n.ContentLanguageHeader); got != i18n.DefaultLanguage {
		t.Errorf("零配置应回退 %q，得到 %q", i18n.DefaultLanguage, got)
	}
}
