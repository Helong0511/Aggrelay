package resload

import "runtime"

// Bounds 限制单次调度的资源边界，防止某一方向占满后饿死其他模块。
type Bounds struct {
	MinShare        int
	BackgroundFloor int
	MaxProcs        int
	MinProcs        int
	PoolMax         int
	PoolMinOpen     int
	PoolFloorShare  int
	MemoryBaseMiB   int64
	MemoryMinMiB    int64
	MemoryMaxMiB    int64
	MaxInFlight     int
	StepShare       int
}

// DefaultBounds 根据 CPU、连接池与并发上限推导资源调度的安全边界。
func DefaultBounds(poolMax, maxInFlight int, memoryBaseMiB int64) Bounds {
	procs := runtime.NumCPU()
	if procs < 1 {
		procs = 1
	}
	minProcs := procs / 2
	if minProcs < 1 {
		minProcs = 1
	}
	if poolMax < 4 {
		poolMax = 4
	}
	if maxInFlight < 4 {
		maxInFlight = 4
	}
	if memoryBaseMiB < 128 {
		memoryBaseMiB = 384
	}
	minMem := memoryBaseMiB * 60 / 100
	if minMem < 128 {
		minMem = 128
	}
	minOpen := poolMax * 50 / 100
	if minOpen < 4 {
		minOpen = 4
	}
	if minOpen > poolMax {
		minOpen = poolMax
	}
	return Bounds{
		MinShare: 15, BackgroundFloor: 10, MaxProcs: procs, MinProcs: minProcs,
		PoolMax: poolMax, PoolMinOpen: minOpen, PoolFloorShare: 20,
		MemoryBaseMiB: memoryBaseMiB, MemoryMinMiB: minMem, MemoryMaxMiB: memoryBaseMiB,
		MaxInFlight: maxInFlight, StepShare: 10,
	}
}

// BaselineAllocation 返回平衡档位的基线资源分配。
func BaselineAllocation(b Bounds) Allocation {
	a := Allocation{
		Profile:       ProfileBalanced,
		CPUWeightRead: 40, CPUWeightWrite: 35, CPUWeightBG: 25,
		GOMAXPROCS: b.MaxProcs, MemoryLimitMiB: b.MemoryBaseMiB, GCPercent: 100,
		PoolMaxOpen: b.PoolMax, PoolMaxIdle: b.PoolMax / 2,
		PoolReadShare: 50, PoolWriteShare: 50, ReadRoute: RoutePrimary,
		BackgroundBatch: 10, CPUNice: 0,
	}
	if a.PoolMaxIdle < 2 {
		a.PoolMaxIdle = 2
	}
	fillAdmit(&a, b)
	return a
}

// Plan 根据判定生成目标配额，再按步长逼近，并夹紧到边界。
func Plan(prev Allocation, d Decision, s Snapshot, b Bounds, hasReplica bool) Allocation {
	target := BaselineAllocation(b)
	target.Profile = d.Profile
	switch d.Profile {
	case ProfileReadPriority:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 60, 25, 15
		target.PoolReadShare, target.PoolWriteShare = 70, 30
		target.PoolMaxIdle = b.PoolMax * 3 / 4
		target.GOMAXPROCS = b.MaxProcs
		if hasReplica {
			target.ReadRoute = RouteReplica
		}
	case ProfileWritePriority:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 25, 60, 15
		target.PoolReadShare, target.PoolWriteShare = 30, 70
		target.PoolMaxOpen = b.PoolMax
		target.GOMAXPROCS = b.MaxProcs
		target.CPUNice = -1
		target.ReadRoute = RoutePrimary
	case ProfileQueuePriority:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 30, 30, 40
		target.PoolReadShare, target.PoolWriteShare = 40, 60
		target.BackgroundBatch = 24
		target.GOMAXPROCS = b.MaxProcs
	case ProfileLatency:
		if d.Direction == ClassWrite {
			target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 28, 52, 20
			target.PoolReadShare, target.PoolWriteShare = 35, 65
		} else {
			target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 55, 28, 17
			target.PoolReadShare, target.PoolWriteShare = 65, 35
			if hasReplica {
				target.ReadRoute = RouteReplica
			}
		}
		target.GOMAXPROCS = b.MaxProcs
	case ProfileCPUPressure:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 50, 35, 15
		target.GOMAXPROCS = b.MaxProcs
		target.BackgroundBatch = 6
		target.CPUNice = 1
	case ProfileMemPressure:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 40, 35, 25
		target.MemoryLimitMiB = b.MemoryMinMiB
		target.GCPercent = 50
		target.PoolMaxIdle = maxInt(2, b.PoolMax/4)
		target.GOMAXPROCS = b.MinProcs
	case ProfileIOPressure:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 30, 45, 25
		target.PoolMaxOpen = maxInt(b.PoolMinOpen, b.PoolMax*3/4)
		target.BackgroundBatch = 6
		target.ReadRoute = RoutePrimary
	case ProfileNetPressure:
		target.CPUWeightRead, target.CPUWeightWrite, target.CPUWeightBG = 50, 30, 20
		target.BackgroundBatch = 6
		target.PoolMaxIdle = maxInt(2, b.PoolMax/3)
	}
	if s.Host.CPUPercent < 40 && d.Profile == ProfileBalanced {
		target.GOMAXPROCS = b.MaxProcs
	}
	next := stepToward(prev, target, b)
	return clampAllocation(next, b)
}

func stepToward(prev, target Allocation, b Bounds) Allocation {
	out := target
	out.CPUWeightRead = stepInt(prev.CPUWeightRead, target.CPUWeightRead, b.StepShare)
	out.CPUWeightWrite = stepInt(prev.CPUWeightWrite, target.CPUWeightWrite, b.StepShare)
	out.CPUWeightBG = stepInt(prev.CPUWeightBG, target.CPUWeightBG, b.StepShare)
	out.PoolReadShare = stepInt(prev.PoolReadShare, target.PoolReadShare, b.StepShare)
	out.PoolWriteShare = 100 - out.PoolReadShare
	out.GOMAXPROCS = stepInt(prev.GOMAXPROCS, target.GOMAXPROCS, 1)
	out.PoolMaxOpen = stepInt(prev.PoolMaxOpen, target.PoolMaxOpen, maxInt(1, b.PoolMax/8))
	out.PoolMaxIdle = stepInt(prev.PoolMaxIdle, target.PoolMaxIdle, maxInt(1, b.PoolMax/8))
	return out
}

func clampAllocation(a Allocation, b Bounds) Allocation {
	if a.CPUWeightBG < b.BackgroundFloor {
		a.CPUWeightBG = b.BackgroundFloor
	}
	if a.CPUWeightRead < b.MinShare {
		a.CPUWeightRead = b.MinShare
	}
	if a.CPUWeightWrite < b.MinShare {
		a.CPUWeightWrite = b.MinShare
	}
	sum := a.CPUWeightRead + a.CPUWeightWrite + a.CPUWeightBG
	if sum <= 0 {
		sum = 1
	}
	a.CPUWeightRead = a.CPUWeightRead * 100 / sum
	a.CPUWeightWrite = a.CPUWeightWrite * 100 / sum
	a.CPUWeightBG = 100 - a.CPUWeightRead - a.CPUWeightWrite
	if a.CPUWeightBG < b.BackgroundFloor {
		need := b.BackgroundFloor - a.CPUWeightBG
		a.CPUWeightBG = b.BackgroundFloor
		if a.CPUWeightRead >= a.CPUWeightWrite && a.CPUWeightRead-need >= b.MinShare {
			a.CPUWeightRead -= need
		} else if a.CPUWeightWrite-need >= b.MinShare {
			a.CPUWeightWrite -= need
		}
		a.CPUWeightBG = 100 - a.CPUWeightRead - a.CPUWeightWrite
	}
	if a.PoolReadShare < b.PoolFloorShare {
		a.PoolReadShare = b.PoolFloorShare
	}
	if a.PoolReadShare > 100-b.PoolFloorShare {
		a.PoolReadShare = 100 - b.PoolFloorShare
	}
	a.PoolWriteShare = 100 - a.PoolReadShare
	if a.GOMAXPROCS < b.MinProcs {
		a.GOMAXPROCS = b.MinProcs
	}
	if a.GOMAXPROCS > b.MaxProcs {
		a.GOMAXPROCS = b.MaxProcs
	}
	if a.MemoryLimitMiB < b.MemoryMinMiB {
		a.MemoryLimitMiB = b.MemoryMinMiB
	}
	if a.MemoryLimitMiB > b.MemoryMaxMiB {
		a.MemoryLimitMiB = b.MemoryMaxMiB
	}
	if a.GCPercent < 40 {
		a.GCPercent = 40
	}
	if a.GCPercent > 200 {
		a.GCPercent = 200
	}
	if a.PoolMaxOpen < b.PoolMinOpen {
		a.PoolMaxOpen = b.PoolMinOpen
	}
	if a.PoolMaxOpen > b.PoolMax {
		a.PoolMaxOpen = b.PoolMax
	}
	if a.PoolMaxIdle < 2 {
		a.PoolMaxIdle = 2
	}
	if a.PoolMaxIdle > a.PoolMaxOpen {
		a.PoolMaxIdle = a.PoolMaxOpen
	}
	if a.BackgroundBatch < 4 {
		a.BackgroundBatch = 4
	}
	if a.BackgroundBatch > 32 {
		a.BackgroundBatch = 32
	}
	if a.ReadRoute != RouteReplica {
		a.ReadRoute = RoutePrimary
	}
	fillAdmit(&a, b)
	return a
}

func fillAdmit(a *Allocation, b Bounds) {
	a.AdmitRead = maxInt(1, b.MaxInFlight*a.CPUWeightRead/100)
	a.AdmitWrite = maxInt(1, b.MaxInFlight*a.CPUWeightWrite/100)
	a.AdmitBackground = maxInt(1, b.MaxInFlight*a.CPUWeightBG/100)
}

func stepInt(from, to, step int) int {
	if step < 1 {
		step = 1
	}
	if to > from+step {
		return from + step
	}
	if to < from-step {
		return from - step
	}
	return to
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// SamePlan 判断配额是否发生实质变化。
func SamePlan(a, b Allocation) bool {
	return a.Profile == b.Profile &&
		a.CPUWeightRead == b.CPUWeightRead &&
		a.CPUWeightWrite == b.CPUWeightWrite &&
		a.CPUWeightBG == b.CPUWeightBG &&
		a.GOMAXPROCS == b.GOMAXPROCS &&
		a.MemoryLimitMiB == b.MemoryLimitMiB &&
		a.GCPercent == b.GCPercent &&
		a.PoolMaxOpen == b.PoolMaxOpen &&
		a.PoolMaxIdle == b.PoolMaxIdle &&
		a.PoolReadShare == b.PoolReadShare &&
		a.ReadRoute == b.ReadRoute &&
		a.AdmitRead == b.AdmitRead &&
		a.AdmitWrite == b.AdmitWrite &&
		a.BackgroundBatch == b.BackgroundBatch
}

// EvaluateEffect 对比调整前后的负载，判断倾斜是否改善、持平或变差。
func EvaluateEffect(before, after Snapshot) Effect {
	e := Effect{
		LatencyDeltaMs:  after.Runtime.P95LatencyMs - before.Runtime.P95LatencyMs,
		QueueDelta:      after.Runtime.QueueBacklog - before.Runtime.QueueBacklog,
		CPUDelta:        after.Host.CPUPercent - before.Host.CPUPercent,
		ReadRatioAfter:  after.Runtime.ReadRatio,
		WriteRatioAfter: after.Runtime.WriteRatio,
	}
	degraded := e.LatencyDeltaMs > 200 && before.Runtime.P95LatencyMs > 0 && after.Runtime.P95LatencyMs > before.Runtime.P95LatencyMs*1.3
	improved := e.LatencyDeltaMs < -20 || e.QueueDelta < 0 || (e.CPUDelta < -3 && after.Host.CPUPercent < 85)
	switch {
	case degraded && e.QueueDelta > 0:
		e.Status = "degraded"
		e.Summary = "调整后耗时与积压同时上升，准备回退上一档配额"
	case improved:
		e.Status = "improved"
		e.Summary = "调整后耗时、积压或 CPU 占用出现改善"
	default:
		e.Status = "stable"
		e.Summary = "调整后负载变化在观察阈值内"
	}
	return e
}
