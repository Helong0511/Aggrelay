package cache

import (
	"testing"

	"aggrelay/internal/config"
)

func modeConfig(mode string) config.RedisConf {
	return config.RedisConf{
		Host:           "127.0.0.1",
		Port:           6379,
		DialTimeoutMs:  1000,
		ReadTimeoutMs:  800,
		WriteTimeoutMs: 800,
		MaxConcurrent:  64,
		Mode:           mode,
	}
}

func TestNewSingleModeIsDefault(t *testing.T) {
	for _, mode := range []string{"", "single"} {
		client, err := New(modeConfig(mode))
		if err != nil {
			t.Fatalf("Mode=%q 构造失败: %v", mode, err)
		}
		if err := client.Close(); err != nil {
			t.Fatalf("Mode=%q 关闭失败: %v", mode, err)
		}
	}
}

func TestNewSentinelRequiresMasterName(t *testing.T) {
	c := modeConfig("sentinel")
	c.Addrs = []string{"127.0.0.1:26379"}
	if _, err := New(c); err == nil {
		t.Fatal("sentinel 模式缺少 MasterName 应被拒绝")
	}
}

func TestNewSentinelBuildsClient(t *testing.T) {
	c := modeConfig("sentinel")
	c.Addrs = []string{"127.0.0.1:26379"}
	c.MasterName = "aggrelay-master"
	client, err := New(c)
	if err != nil {
		t.Fatalf("sentinel 构造失败: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("sentinel 关闭失败: %v", err)
	}
}

func TestNewClusterBuildsClient(t *testing.T) {
	c := modeConfig("cluster")
	c.Addrs = []string{"127.0.0.1:7001", "127.0.0.1:7002"}
	client, err := New(c)
	if err != nil {
		t.Fatalf("cluster 构造失败: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("cluster 关闭失败: %v", err)
	}
}

func TestNewRejectsUnknownMode(t *testing.T) {
	if _, err := New(modeConfig("mesh")); err == nil {
		t.Fatal("未知 Redis Mode 应被拒绝")
	}
}
