package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/core/conf"
)

func profileConfigPath(name string) string {
	return filepath.Join("..", "..", "configs", "profiles", name+".yaml")
}

func loadProfileConfig(t *testing.T, name string) Config {
	t.Helper()
	var c Config
	if err := conf.Load(profileConfigPath(name), &c); err != nil {
		t.Fatalf("加载 %s 配置失败: %v", name, err)
	}
	return c
}

func TestAllProfileConfigsPassValidation(t *testing.T) {
	for _, name := range []string{"l1", "l2", "l3", "l4"} {
		t.Run(name, func(t *testing.T) {
			c := loadProfileConfig(t, name)
			if err := c.Validate(); err != nil {
				t.Fatalf("%s 配置校验失败: %v", name, err)
			}
			def, err := c.EffectiveProfile()
			if err != nil || string(def.Name) != name {
				t.Fatalf("%s 档位解析错误: def=%+v err=%v", name, def, err)
			}
		})
	}
}

func TestL1ConfigResolvesMinimalTopology(t *testing.T) {
	c := loadProfileConfig(t, "l1")
	adapters, err := c.EffectiveAdapters()
	if err != nil {
		t.Fatalf("适配器解析失败: %v", err)
	}
	if adapters.Cache != "none" || adapters.Limiter != "local" {
		t.Fatalf("L1 应为无 Redis 拓扑，实际 %+v", adapters)
	}
	features, err := c.EffectiveFeatures()
	if err != nil {
		t.Fatalf("功能集解析失败: %v", err)
	}
	if features.Events || features.Tasks || features.ChunkedUpload ||
		features.Webhooks || features.Notifications {
		t.Fatalf("L1 显式功能覆盖未生效: %+v", features)
	}
	if !features.Files || !features.Registration {
		t.Fatalf("L1 应保留文件中心与注册审批: %+v", features)
	}
	if c.App.MaxInFlight != 32 || c.Database.MaxOpenConns != 12 {
		t.Fatalf("L1 并发参数未按 2 核 4G 收敛: %+v / %+v", c.App, c.Database)
	}
}

func TestL2ConfigKeepsOriginalBaseline(t *testing.T) {
	c := loadProfileConfig(t, "l2")
	features, err := c.EffectiveFeatures()
	if err != nil {
		t.Fatalf("功能集解析失败: %v", err)
	}
	if !features.Files || !features.Events || !features.Tasks || !features.Webhooks {
		t.Fatalf("L2 应继承全功能默认集: %+v", features)
	}
	adapters, err := c.EffectiveAdapters()
	if err != nil {
		t.Fatalf("适配器解析失败: %v", err)
	}
	if adapters.Cache != "redis-single" || adapters.Limiter != "redis" {
		t.Fatalf("L2 应保持原始 Redis 拓扑: %+v", adapters)
	}
	if c.MaxConns != 128 || c.Database.MaxOpenConns != 32 {
		t.Fatal("L2 应保持原始预算参数")
	}
}

func TestL3ConfigAllowsSeparatedComponents(t *testing.T) {
	c := loadProfileConfig(t, "l3")
	if c.Network.BindMode != "private" {
		t.Fatalf("L3 应使用 private 网络模式，实际 %q", c.Network.BindMode)
	}
	if !strings.Contains(c.Database.Host, "internal") {
		t.Fatalf("L3 数据库应指向独立主机，实际 %q", c.Database.Host)
	}
	if c.MaxConns != 256 || c.App.MaxInFlight != 256 {
		t.Fatal("L3 参数应已放大")
	}
}

func TestL4ConfigResolvesClusterTopology(t *testing.T) {
	c := loadProfileConfig(t, "l4")
	adapters, err := c.EffectiveAdapters()
	if err != nil {
		t.Fatalf("适配器解析失败: %v", err)
	}
	if adapters.Cache != "redis-cluster" || adapters.Database != "readwrite-split" {
		t.Fatalf("L4 适配器不符: %+v", adapters)
	}
	if c.Redis.Mode != "cluster" || len(c.Redis.Addrs) != 3 {
		t.Fatalf("L4 Redis 集群节点未正确解析: %+v", c.Redis)
	}
	if c.Database.ReadHost == "" || c.Database.ReadDSN() == "" {
		t.Fatal("L4 应配置并生成读副本 DSN")
	}
	if c.Network.BindMode != "any" || c.Host != "0.0.0.0" {
		t.Fatal("L4 应允许通配监听")
	}
}

func TestLoadL1DoesNotRequireRedisSecret(t *testing.T) {
	t.Setenv("AGGRELAY_DB_PASSWORD", "db-secret")
	t.Setenv("AGGRELAY_JWT_SECRET", "01234567890123456789012345678901")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "")
	t.Setenv("AGGRELAY_WEBHOOK_SECRET", "")

	cfg, err := Load(profileConfigPath("l1"))
	if err != nil {
		t.Fatalf("L1 不应要求 Redis 密码，实际错误: %v", err)
	}
	if cfg.Redis.Password() != "" {
		t.Fatal("Cache=none 时不应解析 Redis 密码")
	}
	if len(cfg.Auth.JWTSecret()) < 32 {
		t.Fatal("JWT 密钥应正常解析")
	}
}
