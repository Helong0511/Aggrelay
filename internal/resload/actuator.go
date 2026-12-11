package resload

import (
	"database/sql"
	"fmt"
	"runtime"
	"runtime/debug"
	"sync/atomic"
)

var readRoute atomic.Value

func init() {
	readRoute.Store(RoutePrimary)
}

// ReadRoute 返回当前读请求路由策略，供查询路径选择主库或读副本。
func ReadRoute() string {
	if v, ok := readRoute.Load().(string); ok && v != "" {
		return v
	}
	return RoutePrimary
}

// PreferReplica 表示当前策略允许把可延迟读导向读副本。
func PreferReplica() bool { return ReadRoute() == RouteReplica }

// ChooseReadDB 按当前路由策略选择读连接。无副本时始终返回主库。
func ChooseReadDB(primary, replica *sql.DB) *sql.DB {
	if PreferReplica() && replica != nil && replica != primary {
		return replica
	}
	return primary
}

var backgroundBatch atomic.Int64

func init() { backgroundBatch.Store(10) }

// BackgroundBatch 返回当前后台领取批量，供事件投递等消费路径读取。
func BackgroundBatch() int {
	n := int(backgroundBatch.Load())
	if n < 1 {
		return 10
	}
	return n
}

type actuator struct {
	writer *sql.DB
	reader *sql.DB
}

func (a *actuator) Apply(plan Allocation) []string {
	applied := make([]string, 0, 8)
	prev := runtime.GOMAXPROCS(plan.GOMAXPROCS)
	applied = append(applied, fmt.Sprintf("GOMAXPROCS %d -> %d", prev, plan.GOMAXPROCS))

	debug.SetMemoryLimit(plan.MemoryLimitMiB * 1024 * 1024)
	applied = append(applied, fmt.Sprintf("memory_limit_mib=%d", plan.MemoryLimitMiB))
	debug.SetGCPercent(plan.GCPercent)
	applied = append(applied, fmt.Sprintf("gc_percent=%d", plan.GCPercent))

	if a != nil && a.writer != nil {
		a.writer.SetMaxOpenConns(plan.PoolMaxOpen)
		a.writer.SetMaxIdleConns(plan.PoolMaxIdle)
		applied = append(applied, fmt.Sprintf("pool_open=%d idle=%d read_share=%d write_share=%d",
			plan.PoolMaxOpen, plan.PoolMaxIdle, plan.PoolReadShare, plan.PoolWriteShare))
	}
	if a != nil && a.reader != nil && a.reader != a.writer {
		readOpen := maxInt(2, plan.PoolMaxOpen*plan.PoolReadShare/100)
		writeOpen := maxInt(2, plan.PoolMaxOpen*plan.PoolWriteShare/100)
		a.reader.SetMaxOpenConns(readOpen)
		a.writer.SetMaxOpenConns(writeOpen)
		applied = append(applied, fmt.Sprintf("replica_open=%d writer_open=%d", readOpen, writeOpen))
	}
	readRoute.Store(plan.ReadRoute)
	applied = append(applied, "read_route="+plan.ReadRoute)
	backgroundBatch.Store(int64(plan.BackgroundBatch))
	applied = append(applied, fmt.Sprintf("background_batch=%d", plan.BackgroundBatch))
	applied = append(applied, fmt.Sprintf("admit read=%d write=%d background=%d", plan.AdmitRead, plan.AdmitWrite, plan.AdmitBackground))

	if note := applyCPUWeight(plan); note != "" {
		applied = append(applied, note)
	}
	return applied
}

func applyCPUWeight(plan Allocation) string {
	return applyOSCPUWeight(plan)
}
