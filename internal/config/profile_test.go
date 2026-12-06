package config

import (
	"strings"
	"testing"

	"aggrelay/internal/profile"
)

func TestL3AcceptsScaledUpLimits(t *testing.T) {
	c := validConfig()
	c.Profile = "l3"
	c.MaxConns = 256
	c.Timeout = 60000
	c.Database.MaxOpenConns = 64
	c.Redis.MaxConcurrent = 96
	c.App.MaxInFlight = 256
	if err := c.Validate(); err != nil {
		t.Fatalf("L3 应接受放大的并发参数，实际错误: %v", err)
	}
}

func TestL2StillRejectsScaledUpLimits(t *testing.T) {
	c := validConfig()
	c.MaxConns = 256
	if err := c.Validate(); err == nil {
		t.Fatal("L2 仍应拒绝超过 128 的 MaxConns")
	}
}

func TestL3AllowsRemoteDependencies(t *testing.T) {
	c := validConfig()
	c.Profile = "l3"
	c.Database.Host = "pg.internal.example"
	c.Redis.Host = "redis.internal.example"
	if err := c.Validate(); err != nil {
		t.Fatalf("L3 应允许内网主机名作为依赖地址，实际错误: %v", err)
	}
}

func TestLoopbackProfileRejectsRemoteDependencies(t *testing.T) {
	c := validConfig()
	c.Database.Host = "10.0.0.5"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "回环") {
		t.Fatalf("默认档位应拒绝远程数据库地址，实际: %v", err)
	}
}

func TestBindModePrivateAllowsPrivateHTTPHost(t *testing.T) {
	c := validConfig()
	c.Network.BindMode = "private"
	c.Host = "10.0.0.5"
	if err := c.Validate(); err != nil {
		t.Fatalf("private 模式应允许 RFC1918 监听地址，实际错误: %v", err)
	}
}

func TestBindModeAnyAllowsWildcardHost(t *testing.T) {
	c := validConfig()
	c.Network.BindMode = "any"
	c.Host = "0.0.0.0"
	if err := c.Validate(); err != nil {
		t.Fatalf("any 模式应允许通配监听，实际错误: %v", err)
	}
}

func TestBindModeRejectsUnknownValue(t *testing.T) {
	c := validConfig()
	c.Network.BindMode = "everywhere"
	if err := c.Validate(); err == nil {
		t.Fatal("未知 BindMode 应被拒绝")
	}
}

func TestEffectiveFeaturesFollowsProfile(t *testing.T) {
	l1 := validConfig()
	l1.Profile = "l1"
	features, err := l1.EffectiveFeatures()
	if err != nil {
		t.Fatalf("读取 L1 功能集失败: %v", err)
	}
	if features.Events || features.Tasks || features.Webhooks ||
		features.Notifications || features.ChunkedUpload {
		t.Fatal("L1 应关闭重后台模块")
	}
	if !features.Files || !features.Registration {
		t.Fatal("L1 应保留文件中心与注册审批")
	}

	l2 := validConfig()
	defaults, err := l2.EffectiveFeatures()
	if err != nil {
		t.Fatalf("读取默认功能集失败: %v", err)
	}
	if defaults != (profile.Features{
		Registration: true, Files: true, ChunkedUpload: true,
		Tasks: true, Events: true, Webhooks: true, Notifications: true,
	}) {
		t.Fatalf("默认档位应启用全部功能，实际 %+v", defaults)
	}
}

func TestFeatureOverrideAndDependencyCheck(t *testing.T) {
	off := false
	on := true

	c := validConfig()
	c.Features.Notifications = &off
	features, err := c.EffectiveFeatures()
	if err != nil {
		t.Fatalf("显式关闭通知失败: %v", err)
	}
	if features.Notifications {
		t.Fatal("显式覆盖应生效")
	}

	c = validConfig()
	c.Features.Files = &off
	c.Features.ChunkedUpload = &on
	if _, err := c.EffectiveFeatures(); err == nil {
		t.Fatal("分片上传依赖文件中心，非法组合应被拒绝")
	}
}

func TestEffectiveAdaptersDefaults(t *testing.T) {
	c := validConfig()
	a, err := c.EffectiveAdapters()
	if err != nil {
		t.Fatalf("读取默认适配器失败: %v", err)
	}
	if a.Storage != "local" || a.Cache != "redis-single" || a.Limiter != "redis" ||
		a.Database != "single" || a.WorkerCoordinator != "none" {
		t.Fatalf("默认适配器不符合 L2 基线: %+v", a)
	}
}

func TestAdaptersRejectInconsistentCacheAndLimiter(t *testing.T) {
	c := validConfig()
	c.Adapters.Cache = "none"
	if _, err := c.EffectiveAdapters(); err == nil {
		t.Fatal("Cache=none 与 Limiter=redis 的组合应被拒绝")
	}
	c.Adapters.Limiter = "local"
	if _, err := c.EffectiveAdapters(); err != nil {
		t.Fatalf("Cache=none + Limiter=local 应合法，实际: %v", err)
	}
}

func TestAdaptersRequireReadReplicaForSplit(t *testing.T) {
	c := validConfig()
	c.Adapters.Database = "readwrite-split"
	if _, err := c.EffectiveAdapters(); err == nil {
		t.Fatal("读写分离但未配置读副本应被拒绝")
	}
	c.Database.ReadHost = "127.0.0.1"
	c.Database.ReadPort = 6433
	if _, err := c.EffectiveAdapters(); err != nil {
		t.Fatalf("配置读副本后应通过，实际: %v", err)
	}
}

func TestRedisClusterAddrsValidation(t *testing.T) {
	c := validConfig()
	c.Redis.Mode = "cluster"
	if err := c.Validate(); err == nil {
		t.Fatal("cluster 模式缺少 Addrs 应被拒绝")
	}
	c.Redis.Addrs = []string{"10.0.0.1:6379", "10.0.0.2:6379"}
	if err := c.Validate(); err == nil {
		t.Fatal("L2 档位下 cluster 使用非回环地址应被拒绝")
	}
	c.Profile = "l4"
	if err := c.Validate(); err != nil {
		t.Fatalf("L4 应允许 Redis 集群地址，实际: %v", err)
	}
}

func TestReadDSNEmptyWithoutReplica(t *testing.T) {
	c := validConfig()
	if c.Database.ReadDSN() != "" {
		t.Fatal("未配置读副本时 ReadDSN 应为空")
	}
	c.Database.ReadHost = "127.0.0.1"
	c.Database.ReadPort = 6433
	dsn := c.Database.ReadDSN()
	if !strings.Contains(dsn, "6433") || !strings.Contains(dsn, "aggrelay-api-reader") {
		t.Fatalf("读副本 DSN 应包含端口与应用名，实际 %q", dsn)
	}
}

func TestAddressesForSingleAndCluster(t *testing.T) {
	c := validConfig()
	if got := c.Redis.Addresses(); len(got) != 1 || got[0] != "127.0.0.1:6379" {
		t.Fatalf("single 模式地址不符: %v", got)
	}
	c.Redis.Mode = "cluster"
	c.Redis.Addrs = []string{"10.0.0.1:6379", "10.0.0.2:6379"}
	if got := c.Redis.Addresses(); len(got) != 2 || got[0] != "10.0.0.1:6379" {
		t.Fatalf("cluster 模式地址不符: %v", got)
	}
}
