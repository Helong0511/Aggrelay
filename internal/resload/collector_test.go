package resload

import (
	"runtime"
	"testing"
	"time"
)

func TestProcessCPUPercentBounds(t *testing.T) {
	if got := processCPUPercent(cpuTimes{proc: 10}, cpuTimes{proc: 5}, 1); got != 0 {
		t.Fatalf("计数器回退时应返回 0，实际 %v", got)
	}
	if got := processCPUPercent(cpuTimes{proc: 10}, cpuTimes{proc: 10}, 0); got != 0 {
		t.Fatalf("elapsed 为 0 时应返回 0，实际 %v", got)
	}
	// 100ns -> 秒：1e7 表示 1 秒 CPU 时间；1 秒墙钟下期望 100/NumCPU%。
	expected := 100 / float64(runtime.NumCPU())
	got := processCPUPercent(cpuTimes{proc: 0}, cpuTimes{proc: 1e7}, 1)
	if got < expected-1 || got > expected+1 {
		t.Fatalf("期望约 %.1f%%，实际 %v", expected, got)
	}
	// 多核下 2 秒 CPU 时间 / 1 秒墙钟 / N 核应被 clamp 到 100% 以内。
	if got := processCPUPercent(cpuTimes{}, cpuTimes{proc: 2e7}, 0.001); got > 100 || got < 0 {
		t.Fatalf("百分比必须落在 0..100，实际 %v", got)
	}
}

func TestHostSamplerSample(t *testing.T) {
	s := newHostSampler()
	first := s.Sample()
	if first.CPUPercent < 0 || first.CPUPercent > 100 || first.ProcessCPU < 0 || first.ProcessCPU > 100 {
		t.Fatalf("首次采样越界: %+v", first)
	}
	if first.CollectedAt.IsZero() {
		t.Fatal("采样时间不应为零")
	}
	time.Sleep(2 * time.Millisecond)
	second := s.Sample()
	if second.ProcessCPU < 0 || second.ProcessCPU > 100 || second.CPUPercent < 0 || second.CPUPercent > 100 {
		t.Fatalf("二次采样越界: %+v", second)
	}
}
