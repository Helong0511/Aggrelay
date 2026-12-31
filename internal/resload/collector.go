package resload

import (
	"runtime"
	"sync"
	"time"
)

// hostSampler 保存上一次计数器，用于计算速率。
type hostSampler struct {
	mu       sync.Mutex
	prevCPU  cpuTimes
	prevProc cpuTimes
	prevDisk diskTimes
	prevNet  netTimes
	prevAt   time.Time
	ready    bool
}

type cpuTimes struct {
	idle  uint64
	total uint64
	proc  uint64
}

type diskTimes struct {
	busyMs uint64
	bytes  uint64
}

type netTimes struct {
	bytes uint64
}

func newHostSampler() *hostSampler { return &hostSampler{} }

func (s *hostSampler) Sample() HostSample {
	now := time.Now()
	cpu, proc, disk, net, mem, rss := readHostCounters()
	s.mu.Lock()
	defer s.mu.Unlock()

	out := HostSample{
		MemoryPercent: mem,
		ProcessRSSMiB: rss,
		Goroutines:    runtime.NumGoroutine(),
		GOMAXPROCS:    runtime.GOMAXPROCS(0),
		CollectedAt:   now.UTC(),
	}
	if s.ready {
		elapsed := now.Sub(s.prevAt).Seconds()
		if elapsed <= 0 {
			elapsed = 1
		}
		if cpu.total > s.prevCPU.total {
			dt := cpu.total - s.prevCPU.total
			di := cpu.idle - s.prevCPU.idle
			if dt > 0 {
				busy := dt - di
				out.CPUPercent = clampPercent(float64(busy) * 100 / float64(dt))
			}
		}
		// 各平台 readHostCounters 已将进程 CPU 时间统一为 100ns 单位；
		// 增量、墙钟与逻辑核数的换算统一由 processCPUPercent 负责。
		out.ProcessCPU = processCPUPercent(s.prevProc, proc, elapsed)
		if disk.busyMs >= s.prevDisk.busyMs {
			out.DiskIOPercent = clampPercent(float64(disk.busyMs-s.prevDisk.busyMs) * 100 / (elapsed * 1000))
		}
		if disk.busyMs == 0 && disk.bytes >= s.prevDisk.bytes {
			// 无忙时计数时，用吞吐相对 200MiB/s 估算利用率。
			rate := float64(disk.bytes-s.prevDisk.bytes) / elapsed
			out.DiskIOPercent = clampPercent(rate * 100 / (200 * 1024 * 1024))
		}
		if net.bytes >= s.prevNet.bytes {
			bps := float64(net.bytes-s.prevNet.bytes) * 8 / elapsed
			out.NetworkMbps = bps / 1e6
			out.NetworkPercent = clampPercent(out.NetworkMbps * 100 / 1000)
		}
	}
	s.prevCPU, s.prevProc, s.prevDisk, s.prevNet = cpu, proc, disk, net
	s.prevAt = now
	s.ready = true
	return out
}

func processCPUPercent(prev, cur cpuTimes, elapsed float64) float64 {
	if elapsed <= 0 || cur.proc < prev.proc {
		return 0
	}
	deltaSec := float64(cur.proc-prev.proc) / 1e7
	n := float64(runtime.NumCPU())
	if n < 1 {
		n = 1
	}
	return clampPercent(deltaSec * 100 / elapsed / n)
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}
