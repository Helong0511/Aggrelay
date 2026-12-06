// Package httpx 的 API 弃用通知支持（契约条款 D-C10）。
//
// 按 HTTP 语义在命中弃用端点时输出 Deprecation / Sunset / Link 响应头。
// 当前母版没有弃用端点，装配时传入空表即可，零行为变化；派生平台只需提供
// 「METHOD /path → 弃用信息」映射即可启用，无需改动 handler。
package httpx

import "net/http"

const (
	// DeprecationHeader 标记端点已弃用（值为弃用生效时间）。
	DeprecationHeader = "Deprecation"
	// SunsetHeader 标记端点计划停止服务的时间（HTTP-date）。
	SunsetHeader = "Sunset"
	// LinkHeader 指向替代资源或迁移文档。
	LinkHeader = "Link"
)

// DeprecationInfo 描述单个端点的弃用通知；任一字段为空则不输出对应头。
type DeprecationInfo struct {
	Deprecation string
	Sunset      string
	Link        string
}

// DeprecationTable 以 "METHOD /path" 为键，例如 "GET /api/v1/legacy"。
type DeprecationTable map[string]DeprecationInfo

// DeprecationMiddleware 为命中弃用表的请求补充标准弃用通知头。
// table 为 nil 或空时是纯透传，不会产生任何响应头。
func DeprecationMiddleware(table DeprecationTable) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if info, ok := table[r.Method+" "+r.URL.Path]; ok {
				if info.Deprecation != "" {
					w.Header().Set(DeprecationHeader, info.Deprecation)
				}
				if info.Sunset != "" {
					w.Header().Set(SunsetHeader, info.Sunset)
				}
				if info.Link != "" {
					w.Header().Add(LinkHeader, info.Link)
				}
			}
			next(w, r)
		}
	}
}
