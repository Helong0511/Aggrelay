package module

import (
	"net/http"
	"sort"
	"strings"
	"sync"

	"aggrelay/internal/platform/access"
)

// RouteBinding 将 HTTP 路径前缀绑定到模块编码（最长前缀匹配）。
type RouteBinding struct {
	ModuleCode string `json:"module_code"`
	PathPrefix string `json:"path_prefix"`
}

// Gate 根据运行时启用集裁决模块是否可访问；可热更新启用集（无需重启进程摘路由）。
type Gate struct {
	mu       sync.RWMutex
	enabled  map[string]struct{}
	bindings []RouteBinding // 按 PathPrefix 长度降序
}

// NewGate 构造门控；bindings 会按前缀长度降序拷贝。
func NewGate(enabled []string, bindings []RouteBinding) *Gate {
	g := &Gate{}
	g.SetEnabled(enabled)
	g.SetBindings(bindings)
	return g
}

// SetEnabled 替换启用模块集合。
func (g *Gate) SetEnabled(enabled []string) {
	set := make(map[string]struct{}, len(enabled))
	for _, code := range enabled {
		code = strings.TrimSpace(code)
		if code != "" {
			set[code] = struct{}{}
		}
	}
	g.mu.Lock()
	g.enabled = set
	g.mu.Unlock()
}

// SetBindings 替换路由绑定（按前缀长度降序，便于最长匹配）。
func (g *Gate) SetBindings(bindings []RouteBinding) {
	cp := append([]RouteBinding(nil), bindings...)
	sort.SliceStable(cp, func(i, j int) bool {
		return len(cp[i].PathPrefix) > len(cp[j].PathPrefix)
	})
	g.mu.Lock()
	g.bindings = cp
	g.mu.Unlock()
}

// Enabled 判断模块是否在启用集中。
func (g *Gate) Enabled(code string) bool {
	if g == nil {
		return true
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	_, ok := g.enabled[strings.TrimSpace(code)]
	return ok
}

// Bindings 返回当前路由绑定副本。
func (g *Gate) Bindings() []RouteBinding {
	if g == nil {
		return nil
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]RouteBinding(nil), g.bindings...)
}

// ModuleForPath 按最长前缀匹配路径所属模块；无绑定返回 false。
func (g *Gate) ModuleForPath(path string) (string, bool) {
	if g == nil {
		return "", false
	}
	path = strings.TrimSpace(path)
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, b := range g.bindings {
		if path == b.PathPrefix || strings.HasPrefix(path, b.PathPrefix+"/") {
			return b.ModuleCode, true
		}
	}
	return "", false
}

// Require 包装 Handler：模块未启用时返回 403 + MODULE_DISABLED。
func (g *Gate) Require(code string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !g.Enabled(code) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"code":"` + access.CodeModuleDisabled + `","message":"模块未启用"}`))
				return
			}
			next(w, r)
		}
	}
}

// RequirePath 根据请求路径解析模块后裁决；无绑定时放行（核心路由）。
func (g *Gate) RequirePath() func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if code, ok := g.ModuleForPath(r.URL.Path); ok && !g.Enabled(code) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"code":"` + access.CodeModuleDisabled + `","message":"模块未启用"}`))
				return
			}
			next(w, r)
		}
	}
}
