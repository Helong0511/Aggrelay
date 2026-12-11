//go:build !linux && !windows

package resload

import "runtime"

func readHostCounters() (cpuTimes, cpuTimes, diskTimes, netTimes, float64, float64) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return cpuTimes{}, cpuTimes{proc: ms.PauseTotalNs / 100}, diskTimes{}, netTimes{}, 0, float64(ms.Sys) / (1024 * 1024)
}
