//go:build !linux

package resload

import "fmt"

func applyOSCPUWeight(plan Allocation) string {
	return fmt.Sprintf("cpu_weight read=%d write=%d background=%d", plan.CPUWeightRead, plan.CPUWeightWrite, plan.CPUWeightBG)
}
