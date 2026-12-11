package resload_test

import (
	"testing"

	"aggrelay/internal/resload"
)

func TestClassifyReadHeavyPrefersReadPath(t *testing.T) {
	snap := resload.Snapshot{
		Host: resload.HostSample{CPUPercent: 30, MemoryPercent: 40},
		Runtime: resload.RuntimeSample{
			Requests: 20, Reads: 18, Writes: 2, ReadRatio: 0.9, WriteRatio: 0.1,
		},
	}
	dec := resload.Classify(snap)
	if dec.Profile != resload.ProfileReadPriority || dec.Direction != resload.ClassRead {
		t.Fatalf("读多写少应判定为读优先，实际 %+v", dec)
	}
}

func TestClassifyWriteHeavyPrefersWritePath(t *testing.T) {
	snap := resload.Snapshot{
		Host: resload.HostSample{CPUPercent: 35, MemoryPercent: 42},
		Runtime: resload.RuntimeSample{
			Requests: 20, Reads: 8, Writes: 12, ReadRatio: 0.4, WriteRatio: 0.6,
		},
	}
	dec := resload.Classify(snap)
	if dec.Profile != resload.ProfileWritePriority || dec.Direction != resload.ClassWrite {
		t.Fatalf("写入占比升高应判定为写优先，实际 %+v", dec)
	}
}

func TestPlanKeepsFloorsAndPoolBounds(t *testing.T) {
	b := resload.DefaultBounds(32, 64, 384)
	prev := resload.BaselineAllocation(b)
	dec := resload.Decision{Profile: resload.ProfileReadPriority, Direction: resload.ClassRead}
	var next resload.Allocation
	for i := 0; i < 8; i++ {
		next = resload.Plan(prev, dec, resload.Snapshot{}, b, true)
		prev = next
	}
	if next.CPUWeightRead < b.MinShare || next.CPUWeightWrite < b.MinShare || next.CPUWeightBG < b.BackgroundFloor {
		t.Fatalf("份额跌破保底: %+v", next)
	}
	if next.PoolReadShare < b.PoolFloorShare || next.PoolWriteShare < b.PoolFloorShare {
		t.Fatalf("连接池份额跌破保底: %+v", next)
	}
	if next.PoolReadShare <= next.PoolWriteShare {
		t.Fatalf("读优先时应提高读连接份额: %+v", next)
	}
	if next.ReadRoute != resload.RouteReplica {
		t.Fatalf("存在读副本时读优先应倾向副本路由: %+v", next)
	}
	if next.GOMAXPROCS < b.MinProcs || next.GOMAXPROCS > b.MaxProcs {
		t.Fatalf("GOMAXPROCS 超出边界: %+v", next)
	}
	if next.MemoryLimitMiB < b.MemoryMinMiB || next.MemoryLimitMiB > b.MemoryMaxMiB {
		t.Fatalf("内存上限超出边界: %+v", next)
	}
	if next.AdmitRead < 1 || next.AdmitWrite < 1 || next.AdmitBackground < 1 {
		t.Fatalf("准入配额不得为 0: %+v", next)
	}
}

func TestMemoryPressureDoesNotDropBelowFloor(t *testing.T) {
	b := resload.DefaultBounds(32, 64, 384)
	prev := resload.BaselineAllocation(b)
	dec := resload.Decision{Profile: resload.ProfileMemPressure, Direction: resload.ClassBackground}
	next := prev
	for i := 0; i < 6; i++ {
		next = resload.Plan(next, dec, resload.Snapshot{Host: resload.HostSample{MemoryPercent: 90}}, b, false)
	}
	if next.MemoryLimitMiB < b.MemoryMinMiB {
		t.Fatalf("内存压力下仍须保留下限: %d < %d", next.MemoryLimitMiB, b.MemoryMinMiB)
	}
	if next.CPUWeightWrite < b.MinShare || next.CPUWeightRead < b.MinShare {
		t.Fatalf("内存压力不得抽空交互份额: %+v", next)
	}
}

func TestEvaluateEffectDetectsRegression(t *testing.T) {
	before := resload.Snapshot{Runtime: resload.RuntimeSample{P95LatencyMs: 100, QueueBacklog: 2}}
	after := resload.Snapshot{Runtime: resload.RuntimeSample{P95LatencyMs: 400, QueueBacklog: 9}}
	effect := resload.EvaluateEffect(before, after)
	if effect.Status != "degraded" {
		t.Fatalf("耗时与积压同时恶化应判定 degraded，实际 %+v", effect)
	}
}

func TestTrafficRatios(t *testing.T) {
	tr := resload.NewTraffic()
	for i := 0; i < 8; i++ {
		tr.Observe("/api/v1/users", "GET", 10_000_000, 200)
	}
	tr.Observe("/api/v1/users", "POST", 20_000_000, 200)
	snap := tr.Snapshot()
	if snap.Reads != 8 || snap.Writes != 1 {
		t.Fatalf("读写计数不符: %+v", snap)
	}
	if snap.ReadRatio < 0.8 {
		t.Fatalf("读占比应偏高: %+v", snap)
	}
}
