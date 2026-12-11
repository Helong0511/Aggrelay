package resload

import "fmt"

const (
	readHeavyRatio  = 0.70
	writeHeavyRatio = 0.45
	minDecideReqs   = 6
	queueHigh       = 40
	latencyHighMs   = 800
	cpuHigh         = 85
	memHigh         = 85
	ioHigh          = 80
	netHigh         = 75
)

// Classify 识别当前负载特征，并给出资源倾斜方向。
// 读多写少时优先保障读路径；写压力升高时把连接与并发配额让给写入。
func Classify(s Snapshot) Decision {
	h, r := s.Host, s.Runtime
	signals := make([]string, 0, 6)
	add := func(sig string) { signals = append(signals, sig) }

	if h.MemoryPercent >= memHigh {
		add(fmt.Sprintf("memory=%.1f", h.MemoryPercent))
		return Decision{Profile: ProfileMemPressure, Direction: ClassBackground, Reason: "内存使用率偏高，优先回收并限制继续膨胀", Signals: signals}
	}
	if h.CPUPercent >= cpuHigh {
		add(fmt.Sprintf("cpu=%.1f", h.CPUPercent))
		return Decision{Profile: ProfileCPUPressure, Direction: ClassRead, Reason: "CPU 使用率偏高，保留交互请求份额并压低后台占用", Signals: signals}
	}
	if r.QueueBacklog >= queueHigh {
		add(fmt.Sprintf("queue=%d", r.QueueBacklog))
		return Decision{Profile: ProfileQueuePriority, Direction: ClassBackground, Reason: "队列积压超过阈值，向后台消费倾斜", Signals: signals}
	}
	if r.Requests >= minDecideReqs && r.ReadRatio >= readHeavyRatio && r.WriteRatio <= 1-readHeavyRatio {
		add(fmt.Sprintf("read_ratio=%.2f", r.ReadRatio))
		add(fmt.Sprintf("write_ratio=%.2f", r.WriteRatio))
		return Decision{Profile: ProfileReadPriority, Direction: ClassRead, Reason: "读请求占比高且写入占比低，资源向读路径倾斜", Signals: signals}
	}
	if r.Requests >= minDecideReqs && r.WriteRatio >= writeHeavyRatio {
		add(fmt.Sprintf("write_ratio=%.2f", r.WriteRatio))
		return Decision{Profile: ProfileWritePriority, Direction: ClassWrite, Reason: "写入请求占比升高，资源向写入路径倾斜", Signals: signals}
	}
	if r.P95LatencyMs >= latencyHighMs && r.Requests > 0 {
		add(fmt.Sprintf("p95_ms=%.1f", r.P95LatencyMs))
		dir := ClassRead
		if r.WriteRatio > r.ReadRatio {
			dir = ClassWrite
		}
		return Decision{Profile: ProfileLatency, Direction: dir, Reason: "接口响应耗时偏高，向当前更慢的业务方向补充并发", Signals: signals}
	}
	if h.DiskIOPercent >= ioHigh {
		add(fmt.Sprintf("disk_io=%.1f", h.DiskIOPercent))
		return Decision{Profile: ProfileIOPressure, Direction: ClassWrite, Reason: "磁盘 IO 繁忙，收敛并发并优先保证写入落盘", Signals: signals}
	}
	if h.NetworkPercent >= netHigh {
		add(fmt.Sprintf("network=%.1f", h.NetworkPercent))
		return Decision{Profile: ProfileNetPressure, Direction: ClassRead, Reason: "网络带宽占用偏高，限制后台批量传输并保留读请求", Signals: signals}
	}
	add("balanced")
	return Decision{Profile: ProfileBalanced, Direction: "balanced", Reason: "负载处于均衡区间，维持保底配额", Signals: signals}
}

// StableDecision 要求同一候选连续出现，避免负载抖动导致频繁倾斜。
// 内存与 CPU 压力立即生效，解除时仍走连续确认。
type StableDecision struct {
	current   Decision
	candidate string
	hits      int
	ready     bool
}

func (s *StableDecision) Observe(next Decision) (Decision, bool) {
	if !s.ready {
		s.current = next
		s.candidate = next.Profile
		s.hits = 1
		s.ready = true
		return next, true
	}
	if next.Profile == s.current.Profile {
		s.candidate = next.Profile
		s.hits = 0
		s.current.Reason = next.Reason
		s.current.Signals = next.Signals
		s.current.Direction = next.Direction
		return s.current, false
	}
	urgent := next.Profile == ProfileMemPressure || next.Profile == ProfileCPUPressure
	if next.Profile != s.candidate {
		s.candidate = next.Profile
		s.hits = 1
	} else {
		s.hits++
	}
	need := 2
	if s.current.Profile == ProfileMemPressure || s.current.Profile == ProfileCPUPressure {
		need = 3
	}
	if urgent || s.hits >= need {
		s.current = next
		s.hits = 0
		return next, true
	}
	return s.current, false
}
