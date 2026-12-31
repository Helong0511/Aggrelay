//go:build !linux && !windows

package resload

import "runtime"

func readHostCounters() (cpuTimes, cpuTimes, diskTimes, netTimes, float64, float64) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	// 该平台未提供进程 CPU 时间采样；GC 暂停总时长不是 CPU 占用时间，
	// 因此不填 proc 字段，ProcessCPU 保持 0 而不是上报失真读数。
	return cpuTimes{}, cpuTimes{}, diskTimes{}, netTimes{}, 0, float64(ms.Sys) / (1024 * 1024)
}
