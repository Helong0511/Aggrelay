//go:build linux

package resload

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func applyOSCPUWeight(plan Allocation) string {
	notes := make([]string, 0, 2)
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, 0, plan.CPUNice); err == nil {
		notes = append(notes, fmt.Sprintf("nice=%d", plan.CPUNice))
	} else {
		notes = append(notes, "nice=unchanged")
	}
	weight := 100
	switch plan.Profile {
	case ProfileReadPriority, ProfileWritePriority, ProfileQueuePriority:
		weight = 160
	case ProfileCPUPressure, ProfileMemPressure:
		weight = 80
	}
	if path := cgroupCPUWeightPath(); path != "" {
		// systemd 单元启用了 ProtectSystem=strict 且 CPUWeight 已由单元管控，
		// 此时写入 cgroup 会失败并静默降级为 nice 调整；这是生产环境的预期行为。
		if err := os.WriteFile(path, []byte(strconv.Itoa(weight)), 0o644); err == nil {
			notes = append(notes, fmt.Sprintf("cpu.weight=%d", weight))
		}
	}
	return strings.Join(notes, " ")
}

func cgroupCPUWeightPath() string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		rel := strings.TrimPrefix(parts[2], "/")
		candidate := filepath.Join("/sys/fs/cgroup", rel, "cpu.weight")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}
