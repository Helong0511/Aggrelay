package app

import (
	"strings"
	"testing"

	"aggrelay/internal/config"
)

// 集群档位必须在建立任何外部连接之前完成配置校验：
// 共享对象存储缺参数时 fail-fast，绝不能静默退化到本地磁盘。
func TestNewRejectsIncompleteObjectStorageConfigBeforeConnecting(t *testing.T) {
	cfg := &config.Config{}
	cfg.Adapters.Storage = "object"
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "ObjectStorage.Endpoint") {
		t.Fatalf("Storage=object 缺少参数应在连接数据库前被拒绝，实际: %v", err)
	}
}

// S4 能力落地后，两种集群适配器不应再以「尚未实现（S4）」为由被拒绝。
// 配置齐全时 New 会继续尝试连接数据库并因无外部依赖而失败，这属于预期；
// 断言只排除「S4 未实现」这一类错误，避免把环境依赖误当成回归失败。
func TestNewNoLongerRejectsImplementedClusterAdapters(t *testing.T) {
	cases := map[string]func(*config.Config){
		"object": func(c *config.Config) {
			c.Adapters.Storage = "object"
			c.ObjectStorage = config.ObjectStorageConf{
				Endpoint: "https://s3.example.com", Region: "ap-guangzhou", Bucket: "aggrelay",
				PathStyle:          true,
				AccessKeyIDEnv:     "AGGRELAY_OBJECT_ACCESS_KEY_ID",
				SecretAccessKeyEnv: "AGGRELAY_OBJECT_SECRET_ACCESS_KEY",
			}
		},
		"pg-advisory": func(c *config.Config) {
			c.Adapters.WorkerCoordinator = "pg-advisory"
		},
	}
	for name, setup := range cases {
		cfg := &config.Config{}
		setup(cfg)
		if _, err := cfg.EffectiveAdapters(); err != nil {
			t.Fatalf("%s 适配器配置应被接受: %v", name, err)
		}
		if _, err := New(cfg); err != nil && strings.Contains(err.Error(), "S4") {
			t.Fatalf("%s 不应再以「S4 未实现」被拒绝: %v", name, err)
		}
	}
}

func TestNewRejectsUnknownProfileBeforeConnecting(t *testing.T) {
	cfg := &config.Config{Profile: "l9"}
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "未知档位") {
		t.Fatalf("未知档位应快速失败，实际: %v", err)
	}
}

func TestNewRejectsInconsistentAdaptersBeforeConnecting(t *testing.T) {
	cfg := &config.Config{}
	cfg.Adapters.Cache = "none"
	cfg.Adapters.Limiter = "redis"
	if _, err := New(cfg); err == nil {
		t.Fatal("Cache=none 与 Limiter=redis 的组合应在连接数据库前被拒绝")
	}
}
