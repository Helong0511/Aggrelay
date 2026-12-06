package httpx

import (
	"net/http"
	"strings"

	"aggrelay/internal/i18n"
)

// LanguageOptions 描述服务的语言协商策略。
// Default 与 Supported 必须来自配置校验过的 BCP 47 标签，避免运行时出现非法响应头。
type LanguageOptions struct {
	// Default 是未匹配时的兜底语言，默认 zh-CN。
	Default string
	// Supported 是服务端已内置译文的语言标签列表。
	Supported []string
}

// LanguageMiddleware 按 RFC 4647 lookup 协商请求语言，并写入标准响应头。
//
// 显式选择优先级高于 Accept-Language：查询参数 > Cookie > X-Aggrelay-Lang > Accept-Language。
// 这样用户/前端的明确选择不会被浏览器默认语言覆盖。
//
// 实现上不包装 ResponseWriter：协商结果写入 Content-Language 头，而所有包装型
// ResponseWriter（幂等捕获、下载审计等）都共享同一个 http.Header，因此业务层
// 无需改动函数签名即可读取语言，也不会破坏 Flusher / ResponseController 等能力。
func LanguageMiddleware(opts LanguageOptions) func(http.HandlerFunc) http.HandlerFunc {
	fallback := opts.Default
	if fallback == "" {
		fallback = i18n.DefaultLanguage
	}
	supported := make([]string, 0, len(opts.Supported))
	for _, v := range opts.Supported {
		if tag, err := i18n.ParseTag(v); err == nil {
			supported = append(supported, tag)
		}
	}
	if len(supported) == 0 {
		supported = []string{fallback}
	}
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			explicit := explicitLanguage(r)
			lang := i18n.Negotiate(
				r.Header.Get("Accept-Language"), supported, explicit, fallback)
			w.Header().Set(i18n.ContentLanguageHeader, lang)
			// 缓存与 CDN 必须按语言分别缓存，否则第一个用户的语言会发给所有人。
			AddVary(w.Header(), i18n.AcceptLanguageValue)
			next(w, r)
		}
	}
}

// explicitLanguage 按既定优先级提取显式语言选择；非法标签直接忽略并回退到协商。
func explicitLanguage(r *http.Request) string {
	candidates := []string{
		r.URL.Query().Get(i18n.QueryParam),
		cookieLanguage(r),
		r.Header.Get(i18n.HeaderOverride),
	}
	for _, v := range candidates {
		if v == "" {
			continue
		}
		if tag, err := i18n.ParseTag(v); err == nil {
			return tag
		}
	}
	return ""
}

func cookieLanguage(r *http.Request) string {
	c, err := r.Cookie(i18n.CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// LanguageOf 返回本次请求协商出的语言；未经过语言中间件时返回空字符串。
func LanguageOf(w http.ResponseWriter) string {
	return strings.TrimSpace(w.Header().Get(i18n.ContentLanguageHeader))
}

// LocalizedMessage 返回当前请求语言下的提示文案。
// Content-Language 未设置（例如单元测试直接调用 handler）时恒等返回源文案，
// 保证存量行为与既有断言完全不变。
func LocalizedMessage(w http.ResponseWriter, source string) string {
	lang := LanguageOf(w)
	if lang == "" {
		return source
	}
	return i18n.Default().Translate(lang, source)
}

// AddVary 把取值追加到 Vary 响应头并去重。
// Vary 允许多个逗号分隔的值，直接 Set 会丢失其它中间件已声明的维度。
func AddVary(h http.Header, values ...string) {
	seen := map[string]bool{}
	parts := []string{}
	for _, existing := range strings.Split(h.Get(i18n.VaryHeader), ",") {
		v := strings.TrimSpace(existing)
		if v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			parts = append(parts, v)
		}
	}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			parts = append(parts, v)
		}
	}
	if len(parts) > 0 {
		h.Set(i18n.VaryHeader, strings.Join(parts, ", "))
	}
}
