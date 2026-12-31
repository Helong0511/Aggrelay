// Package profile 定义母版的四个档位、运行时上限与默认功能集。
//
// 设计约定：
//   - 档位是「同一套代码 + 不同参数」，不是四份代码；
//   - 空值等价于 l2，保证既有配置与测试无需改动即可保持原行为；
//   - 运行时上限以本包为唯一数据源，部署内存/CPU/磁盘预算以
//     configs/resource-budget.json 的 profiles 段为唯一数据源，两者不重复定义。
package profile

import (
	"fmt"
	"strings"
)

// Name 是档位标识。
type Name string

const (
	// L1 极简：2 核 4G 单机，裁掉重后台模块。
	L1 Name = "l1"
	// L2 标准：4 核 8G 单机全组件，项目原始基线。
	L2 Name = "l2"
	// L3 高性能：组件分离到独立主机，参数放大。
	L3 Name = "l3"
	// L4 集群：多应用实例 + 组件集群 + 共享存储。
	L4 Name = "l4"
)

// Target 描述档位的目标硬件。
type Target struct {
	CPUCores  int
	MemoryMiB int
	DiskGB    int
}

// Limits 是运行时配置校验的上限，替代原先写死在 config 包里的 4 核 8G 常量。
type Limits struct {
	HTTPMaxConns        int
	MaxInFlight         int
	MaxRequestBodyBytes int64
	HTTPTimeoutMaxMs    int
	APIDBMaxOpenConns   int
	RedisMaxConcurrent  int
	GOMAXPROCS          int
	GOMEMLIMITMiB       int
}

// Features 是可裁剪的功能开关。Core（认证、RBAC、用户、审计、健康、指标）始终启用。
type Features struct {
	Registration  bool
	Files         bool
	ChunkedUpload bool
	Tasks         bool
	Events        bool
	Webhooks      bool
	Notifications bool
}

// Definition 是单个档位的完整定义。
type Definition struct {
	Name        Name
	Description string
	Target      Target
	Limits      Limits
	// AllowRemoteDependencies 为 true 时允许数据库/Redis 使用非回环地址。
	AllowRemoteDependencies bool
	Features                Features
}

func allFeatures() Features {
	return Features{
		Registration:  true,
		Files:         true,
		ChunkedUpload: true,
		Tasks:         true,
		Events:        true,
		Webhooks:      true,
		Notifications: true,
	}
}

// 只读：包内初始化后禁止修改（含嵌套层级），避免并发写入触发 panic 或配置漂移。
var definitions = map[Name]Definition{
	L1: {
		Name:        L1,
		Description: "极简单机：2 核 4G，单进程 + 本地 PG + Nginx",
		Target:      Target{CPUCores: 2, MemoryMiB: 4096, DiskGB: 60},
		Limits: Limits{
			HTTPMaxConns:        64,
			MaxInFlight:         32,
			MaxRequestBodyBytes: 1 << 30,
			HTTPTimeoutMaxMs:    30000,
			APIDBMaxOpenConns:   12,
			RedisMaxConcurrent:  16,
			GOMAXPROCS:          2,
			GOMEMLIMITMiB:       512,
		},
		AllowRemoteDependencies: false,
		Features: Features{
			Registration:  true,
			Files:         true,
			ChunkedUpload: false,
			Tasks:         false,
			Events:        false,
			Webhooks:      false,
			Notifications: false,
		},
	},
	L2: {
		Name:        L2,
		Description: "标准单机：4 核 8G，PgBouncer + PG + Redis + Nginx 同机",
		Target:      Target{CPUCores: 4, MemoryMiB: 8192, DiskGB: 100},
		Limits: Limits{
			HTTPMaxConns:        128,
			MaxInFlight:         128,
			MaxRequestBodyBytes: 1 << 30,
			HTTPTimeoutMaxMs:    30000,
			APIDBMaxOpenConns:   32,
			RedisMaxConcurrent:  64,
			GOMAXPROCS:          4,
			GOMEMLIMITMiB:       1024,
		},
		AllowRemoteDependencies: false,
		Features:                allFeatures(),
	},
	L3: {
		Name:        L3,
		Description: "高性能：8～16 核 16～32G，组件分离到独立主机",
		Target:      Target{CPUCores: 16, MemoryMiB: 32768, DiskGB: 500},
		Limits: Limits{
			HTTPMaxConns:        512,
			MaxInFlight:         512,
			MaxRequestBodyBytes: 1 << 30,
			HTTPTimeoutMaxMs:    120000,
			APIDBMaxOpenConns:   96,
			RedisMaxConcurrent:  128,
			GOMAXPROCS:          16,
			GOMEMLIMITMiB:       4096,
		},
		AllowRemoteDependencies: true,
		Features:                allFeatures(),
	},
	L4: {
		Name:        L4,
		Description: "集群：多 Nginx / 多 Go 实例 / Redis 集群 / PG 读写分离",
		Target:      Target{CPUCores: 16, MemoryMiB: 32768, DiskGB: 1000},
		Limits: Limits{
			HTTPMaxConns:        1024,
			MaxInFlight:         1024,
			MaxRequestBodyBytes: 1 << 30,
			HTTPTimeoutMaxMs:    120000,
			APIDBMaxOpenConns:   128,
			RedisMaxConcurrent:  256,
			GOMAXPROCS:          16,
			GOMEMLIMITMiB:       4096,
		},
		AllowRemoteDependencies: true,
		Features:                allFeatures(),
	},
}

// Normalize 把配置中的档位字符串规范化；空值等价于 l2。
func Normalize(s string) (Name, error) {
	name := Name(strings.ToLower(strings.TrimSpace(s)))
	if name == "" {
		return L2, nil
	}
	if _, ok := definitions[name]; !ok {
		return "", fmt.Errorf("未知档位 %q，可选值: l1, l2, l3, l4", s)
	}
	return name, nil
}

// Get 返回档位定义；空值返回 l2。
func Get(s string) (Definition, error) {
	name, err := Normalize(s)
	if err != nil {
		return Definition{}, err
	}
	return definitions[name], nil
}

// Names 返回按资源规模升序排列的档位名。
func Names() []Name { return []Name{L1, L2, L3, L4} }
