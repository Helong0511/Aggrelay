package resload

import (
	"sort"
	"strings"
	"sync"
	"time"
)

type moduleBucket struct {
	requests int64
	reads    int64
	writes   int64
	latency  time.Duration
}

// Traffic 累计请求量、读写占比与耗时，供每个调度周期取样后清零窗口计数。
type Traffic struct {
	mu      sync.Mutex
	reads   int64
	writes  int64
	total   int64
	latency time.Duration
	samples []float64
	modules map[string]*moduleBucket
}

// NewTraffic 构造按模块分类的业务流量采样器。
func NewTraffic() *Traffic {
	return &Traffic{modules: map[string]*moduleBucket{}, samples: make([]float64, 0, 256)}
}

// Observe 记录一次已完成请求。GET/HEAD 计为读，其余方法计为写。
func (t *Traffic) Observe(path, method string, d time.Duration, _ int) {
	if t == nil {
		return
	}
	read := method == "GET" || method == "HEAD"
	mod := moduleOf(path)
	ms := float64(d.Microseconds()) / 1000
	t.mu.Lock()
	defer t.mu.Unlock()
	t.total++
	t.latency += d
	if read {
		t.reads++
	} else {
		t.writes++
	}
	if len(t.samples) < 512 {
		t.samples = append(t.samples, ms)
	} else {
		t.samples[int(t.total)%512] = ms
	}
	b := t.modules[mod]
	if b == nil {
		b = &moduleBucket{}
		t.modules[mod] = b
	}
	b.requests++
	b.latency += d
	if read {
		b.reads++
	} else {
		b.writes++
	}
}

// Snapshot 返回窗口统计并重置计数，延迟样本保留最近窗口以便平滑。
func (t *Traffic) Snapshot() RuntimeSample {
	if t == nil {
		return RuntimeSample{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := RuntimeSample{
		Requests: t.total,
		Reads:    t.reads,
		Writes:   t.writes,
		Modules:  make([]ModuleStat, 0, len(t.modules)),
	}
	den := t.reads + t.writes
	if den > 0 {
		out.ReadRatio = float64(t.reads) / float64(den)
		out.WriteRatio = float64(t.writes) / float64(den)
	}
	if t.total > 0 {
		out.AvgLatencyMs = float64(t.latency.Microseconds()) / 1000 / float64(t.total)
	}
	out.P95LatencyMs = percentile(t.samples, 0.95)
	for name, b := range t.modules {
		avg := 0.0
		if b.requests > 0 {
			avg = float64(b.latency.Microseconds()) / 1000 / float64(b.requests)
		}
		out.Modules = append(out.Modules, ModuleStat{
			Module: name, Requests: b.requests, Reads: b.reads, Writes: b.writes, AvgLatencyMs: avg,
		})
	}
	sort.Slice(out.Modules, func(i, j int) bool { return out.Modules[i].Module < out.Modules[j].Module })
	t.reads, t.writes, t.total, t.latency = 0, 0, 0, 0
	t.modules = map[string]*moduleBucket{}
	if len(t.samples) > 128 {
		t.samples = append([]float64(nil), t.samples[len(t.samples)-128:]...)
	}
	return out
}

func percentile(samples []float64, p float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	cp := append([]float64(nil), samples...)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func moduleOf(path string) string {
	switch {
	case strings.HasPrefix(path, "/api/v1/files"):
		return "files"
	case strings.HasPrefix(path, "/api/v1/tasks"):
		return "tasks"
	case strings.HasPrefix(path, "/api/v1/events"):
		return "events"
	case strings.HasPrefix(path, "/api/v1/notifications"):
		return "notifications"
	case strings.HasPrefix(path, "/api/v1/users"), strings.HasPrefix(path, "/api/v1/user"):
		return "users"
	case strings.HasPrefix(path, "/api/v1/auth"):
		return "auth"
	case strings.HasPrefix(path, "/api/v1/scheduler"):
		return "scheduler"
	case strings.HasPrefix(path, "/api/v1/open"):
		return "openapi"
	case strings.HasPrefix(path, "/api/v1/system"):
		return "system"
	case strings.HasPrefix(path, "/api/v1/"):
		return "api"
	default:
		return "system"
	}
}

// ClassifyRequest 把请求归入读、写或后台观察类。调度接口本身不抢占业务配额。
func ClassifyRequest(path, method string) string {
	if strings.HasPrefix(path, "/api/v1/system/resource-schedule") || path == "/healthz" || path == "/readyz" || path == "/metrics" {
		return ClassBackground
	}
	if method == "GET" || method == "HEAD" {
		return ClassRead
	}
	return ClassWrite
}
