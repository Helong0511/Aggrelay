// Package resload 根据服务器与业务实时负载，在秒级周期内动态倾斜进程资源。
// 调整只改运行时参数与准入配额，不重启进程、不中断在途请求。
package resload

import "time"

const (
	ProfileBalanced      = "balanced"
	ProfileReadPriority  = "read_priority"
	ProfileWritePriority = "write_priority"
	ProfileQueuePriority = "queue_priority"
	ProfileLatency       = "latency_priority"
	ProfileCPUPressure   = "cpu_pressure"
	ProfileMemPressure   = "memory_pressure"
	ProfileIOPressure    = "io_pressure"
	ProfileNetPressure   = "network_pressure"

	ClassRead       = "read"
	ClassWrite      = "write"
	ClassBackground = "background"

	RoutePrimary = "primary"
	RouteReplica = "replica_preferred"
)

// HostSample 是一次硬件与进程资源采样。比率为 0~100。
type HostSample struct {
	CPUPercent     float64   `json:"cpu_percent"`
	MemoryPercent  float64   `json:"memory_percent"`
	DiskIOPercent  float64   `json:"disk_io_percent"`
	NetworkPercent float64   `json:"network_percent"`
	NetworkMbps    float64   `json:"network_mbps"`
	ProcessCPU     float64   `json:"process_cpu_percent"`
	ProcessRSSMiB  float64   `json:"process_rss_mib"`
	Goroutines     int       `json:"goroutines"`
	GOMAXPROCS     int       `json:"gomaxprocs"`
	CollectedAt    time.Time `json:"collected_at"`
}

// ModuleStat 描述一个业务模块在采样窗口内的请求特征。
type ModuleStat struct {
	Module       string  `json:"module"`
	Requests     int64   `json:"requests"`
	Reads        int64   `json:"reads"`
	Writes       int64   `json:"writes"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

// RuntimeSample 是业务运行态指标。
type RuntimeSample struct {
	Requests      int64        `json:"requests"`
	Reads         int64        `json:"reads"`
	Writes        int64        `json:"writes"`
	ReadRatio     float64      `json:"read_ratio"`
	WriteRatio    float64      `json:"write_ratio"`
	AvgLatencyMs  float64      `json:"avg_latency_ms"`
	P95LatencyMs  float64      `json:"p95_latency_ms"`
	QueueBacklog  int64        `json:"queue_backlog"`
	OutboxPending int64        `json:"outbox_pending"`
	TaskPending   int64        `json:"task_pending"`
	UploadPending int64        `json:"upload_pending"`
	SchedulerBusy int64        `json:"scheduler_busy"`
	PoolOpen      int          `json:"pool_open"`
	PoolInUse     int          `json:"pool_in_use"`
	PoolWaitCount int64        `json:"pool_wait_count"`
	PoolWaitMs    int64        `json:"pool_wait_ms"`
	Modules       []ModuleStat `json:"modules"`
}

// Snapshot 汇总一次完整采集。
type Snapshot struct {
	Host    HostSample    `json:"host"`
	Runtime RuntimeSample `json:"runtime"`
}

// Decision 是规则引擎对当前负载特征的判定。
type Decision struct {
	Profile   string   `json:"profile"`
	Direction string   `json:"direction"`
	Reason    string   `json:"reason"`
	Signals   []string `json:"signals"`
}

// Allocation 是一次资源倾斜的目标配额。份额之和为 100，且不低于保底。
type Allocation struct {
	Profile         string `json:"profile"`
	CPUWeightRead   int    `json:"cpu_weight_read"`
	CPUWeightWrite  int    `json:"cpu_weight_write"`
	CPUWeightBG     int    `json:"cpu_weight_background"`
	GOMAXPROCS      int    `json:"gomaxprocs"`
	MemoryLimitMiB  int64  `json:"memory_limit_mib"`
	GCPercent       int    `json:"gc_percent"`
	PoolMaxOpen     int    `json:"pool_max_open"`
	PoolMaxIdle     int    `json:"pool_max_idle"`
	PoolReadShare   int    `json:"pool_read_share"`
	PoolWriteShare  int    `json:"pool_write_share"`
	ReadRoute       string `json:"read_route"`
	AdmitRead       int    `json:"admit_read"`
	AdmitWrite      int    `json:"admit_write"`
	AdmitBackground int    `json:"admit_background"`
	BackgroundBatch int    `json:"background_batch"`
	CPUNice         int    `json:"cpu_nice"`
}

// Effect 描述调整后的效果验证结果。
type Effect struct {
	Status          string  `json:"status"`
	LatencyDeltaMs  float64 `json:"latency_delta_ms"`
	QueueDelta      int64   `json:"queue_delta"`
	CPUDelta        float64 `json:"cpu_delta"`
	ReadRatioAfter  float64 `json:"read_ratio_after"`
	WriteRatioAfter float64 `json:"write_ratio_after"`
	Summary         string  `json:"summary"`
}

// Record 是一次可回溯的调度记录。
type Record struct {
	ID         string     `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	Profile    string     `json:"profile"`
	Direction  string     `json:"direction"`
	Reason     string     `json:"reason"`
	Trigger    Snapshot   `json:"trigger"`
	Before     Allocation `json:"before"`
	After      Allocation `json:"after"`
	Applied    []string   `json:"applied"`
	Effect     Effect     `json:"effect"`
	RolledBack bool       `json:"rolled_back"`
}

// Status 是管理端看到的当前调度状态。
type Status struct {
	Enabled    bool       `json:"enabled"`
	Profile    string     `json:"profile"`
	Direction  string     `json:"direction"`
	Reason     string     `json:"reason"`
	Snapshot   Snapshot   `json:"snapshot"`
	Allocation Allocation `json:"allocation"`
	UpdatedAt  time.Time  `json:"updated_at"`
	IntervalMs int        `json:"interval_ms"`
}
