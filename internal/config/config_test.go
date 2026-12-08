package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/rest"
)

func validConfig() Config {
	return Config{
		RestConf: rest.RestConf{
			Host:     "127.0.0.1",
			Port:     8080,
			MaxConns: 128,
			MaxBytes: 100 << 20,
			Timeout:  20000,
		},
		Database: DatabaseConf{
			Host:                   "127.0.0.1",
			Port:                   6432,
			Name:                   "aggrelay",
			User:                   "aggrelay_api",
			PasswordEnv:            "AGGRELAY_DB_PASSWORD",
			SSLMode:                "disable",
			MaxOpenConns:           32,
			MaxIdleConns:           16,
			ConnMaxLifetimeSeconds: 1800,
			ConnMaxIdleTimeSeconds: 300,
			ConnectTimeoutMs:       3000,
		},
		Redis: RedisConf{
			Host:           "127.0.0.1",
			Port:           6379,
			Username:       "aggrelay",
			PasswordEnv:    "AGGRELAY_REDIS_PASSWORD",
			DialTimeoutMs:  1000,
			ReadTimeoutMs:  800,
			WriteTimeoutMs: 800,
			MaxConcurrent:  64,
		},
		App: AppConf{
			ReadHeaderTimeoutMs: 5000,
			IdleTimeoutMs:       60000,
			MaxHeaderBytes:      32768,
			ShutdownTimeoutMs:   25000,
			MaxInFlight:         64,
		},
		Auth: AuthConf{
			JWTSecretEnv:  "AGGRELAY_JWT_SECRET",
			JWTIssuer:     "aggrelay-api",
			JWTAudience:   "aggrelay-web",
			JWTTTLMinutes: 60,
		},
		RateLimit: RateLimitConf{
			LoginPerSecond:         5,
			LoginBurst:             10,
			LoginIdentityPerSecond: 0.2,
			LoginIdentityBurst:     5,
			MaxKeys:                10000,
		},
		FileStorage: FileStorageConf{
			RootDir:                      "./data/files",
			MaxUploadBytes:               104857600,
			PurgeRetentionHours:          168,
			PurgeIntervalMinutes:         60,
			ChunkSizeBytes:               8388608,
			UploadSessionTTLHours:        24,
			UploadCleanupIntervalMinutes: 60,
		},
	}
}

func TestValidateAcceptsBudgetValues(t *testing.T) {
	c := validConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("预算内配置应通过校验，实际错误: %v", err)
	}
}

func TestValidateRejectsNonLoopbackHost(t *testing.T) {
	c := validConfig()
	c.Host = "0.0.0.0"
	if err := c.Validate(); err == nil {
		t.Fatal("监听 0.0.0.0 应被拒绝")
	}
}

func TestValidateRejectsOverBudgetConnections(t *testing.T) {
	c := validConfig()
	c.MaxConns = 129
	if err := c.Validate(); err == nil {
		t.Fatal("HTTP MaxConns 超过 128 应被拒绝")
	}

	c = validConfig()
	c.Database.MaxOpenConns = 33
	if err := c.Validate(); err == nil {
		t.Fatal("数据库 MaxOpenConns 超过 32 应被拒绝")
	}

	c = validConfig()
	c.Redis.MaxConcurrent = 65
	if err := c.Validate(); err == nil {
		t.Fatal("Redis MaxConcurrent 超过 64 应被拒绝")
	}
}

func TestValidateRejectsIdleOverOpen(t *testing.T) {
	c := validConfig()
	c.Database.MaxIdleConns = 33
	if err := c.Validate(); err == nil {
		t.Fatal("MaxIdleConns 大于 MaxOpenConns 应被拒绝")
	}
}

func TestDSNEncodesPasswordAndUsesExecMode(t *testing.T) {
	c := validConfig()
	c.Database.password = "p@ss:w/rd?#"
	dsn := c.Database.DSN()

	if strings.Contains(dsn, "p@ss:w/rd?#") {
		t.Fatalf("密码不得原样出现在 DSN 中: %s", dsn)
	}
	for _, want := range []string{
		"postgres://aggrelay_api:",
		"@127.0.0.1:6432/aggrelay",
		"default_query_exec_mode=exec",
		"sslmode=disable",
		"connect_timeout=3",
		"application_name=aggrelay-api",
	} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("DSN 缺少 %q: %s", want, dsn)
		}
	}
}

func TestLoadReadsSecretsFromEnvironment(t *testing.T) {
	path := writeConfigFile(t)
	t.Setenv("AGGRELAY_DB_PASSWORD", "db-secret")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "redis-secret")
	t.Setenv("AGGRELAY_JWT_SECRET", strings.Repeat("j", 32))

	c, err := Load(path)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	if c.Database.Password() != "db-secret" {
		t.Fatalf("数据库密码未从环境变量读取")
	}
	if c.Redis.Password() != "redis-secret" {
		t.Fatalf("Redis 密码未从环境变量读取")
	}
	if c.Auth.JWTSecret() != strings.Repeat("j", 32) {
		t.Fatalf("JWT 密钥未从环境变量读取")
	}
	if c.Auth.JWTTTL().Minutes() != 60 {
		t.Fatalf("JWT TTL 解析错误: %v", c.Auth.JWTTTL())
	}
}

func TestLoadKeepsNativeMiddlewaresEnabled(t *testing.T) {
	path := writeConfigFile(t)
	t.Setenv("AGGRELAY_DB_PASSWORD", "db-secret")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "redis-secret")
	t.Setenv("AGGRELAY_JWT_SECRET", strings.Repeat("j", 32))

	c, err := Load(path)
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	// 访问日志、panic 恢复等能力由 go-zero 原生中间件提供，默认必须保持开启。
	m := c.Middlewares
	if !m.Log || !m.Recover || !m.Prometheus || !m.Timeout || !m.MaxConns || !m.MaxBytes {
		t.Fatalf("go-zero 原生中间件应默认开启，实际: %+v", m)
	}
	if c.CpuThreshold <= 0 {
		t.Fatalf("CpuThreshold 应大于 0 以启用自适应降载，实际 %d", c.CpuThreshold)
	}
}

func TestLoadRejectsWeakJWTSecret(t *testing.T) {
	path := writeConfigFile(t)
	t.Setenv("AGGRELAY_DB_PASSWORD", "db-secret")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "redis-secret")
	t.Setenv("AGGRELAY_JWT_SECRET", "too-short")

	if _, err := Load(path); err == nil {
		t.Fatal("JWT 密钥不足 32 字节时应加载失败")
	}
}

func TestLoadDatabaseOnlyRequiresDatabaseSecret(t *testing.T) {
	path := writeConfigFile(t)
	t.Setenv("AGGRELAY_DB_PASSWORD", "db-secret")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "")
	t.Setenv("AGGRELAY_JWT_SECRET", "")

	database, err := LoadDatabase(path)
	if err != nil {
		t.Fatalf("仅加载数据库配置失败: %v", err)
	}
	if database.Password() != "db-secret" {
		t.Fatal("数据库密码未从环境变量读取")
	}
	if database.Port != 6432 || database.Name != "aggrelay" {
		t.Fatalf("数据库配置解析错误: %+v", database)
	}
}

func TestValidateRejectsInvalidJWTConfig(t *testing.T) {
	c := validConfig()
	c.Auth.JWTTTLMinutes = 0
	if err := c.Validate(); err == nil {
		t.Fatal("JWT TTL 为 0 应被拒绝")
	}

	c = validConfig()
	c.Auth.JWTIssuer = " "
	if err := c.Validate(); err == nil {
		t.Fatal("空 JWT 签发者应被拒绝")
	}
}

func TestValidateRejectsInvalidRateLimitConfig(t *testing.T) {
	c := validConfig()
	c.RateLimit.LoginPerSecond = 0
	if err := c.Validate(); err == nil {
		t.Fatal("限流速率非正数应被拒绝")
	}

	c = validConfig()
	c.RateLimit.LoginBurst = 0
	if err := c.Validate(); err == nil {
		t.Fatal("限流突发额度为 0 应被拒绝")
	}

	c = validConfig()
	c.RateLimit.LoginIdentityPerSecond = 0.01
	if err := c.Validate(); err == nil {
		t.Fatal("身份限流速率过低应被拒绝")
	}

	c = validConfig()
	c.RateLimit.LoginIdentityBurst = 0
	if err := c.Validate(); err == nil {
		t.Fatal("身份限流突发额度为 0 应被拒绝")
	}

	c = validConfig()
	c.RateLimit.MaxKeys = 999999
	if err := c.Validate(); err == nil {
		t.Fatal("限流 key 上限超过预算应被拒绝")
	}
}

func TestValidateRejectsInvalidMaxInFlight(t *testing.T) {
	c := validConfig()
	c.App.MaxInFlight = 0
	if err := c.Validate(); err == nil {
		t.Fatal("MaxInFlight 为 0 应被拒绝")
	}

	c = validConfig()
	c.App.MaxInFlight = maxHTTPConns + 1
	if err := c.Validate(); err == nil {
		t.Fatal("MaxInFlight 超过 HTTP 连接上限应被拒绝")
	}
}

func TestValidateRejectsInvalidFileStorage(t *testing.T) {
	c := validConfig()
	c.FileStorage.RootDir = "   "
	if err := c.Validate(); err == nil {
		t.Fatal("空存储根目录应被拒绝")
	}

	c = validConfig()
	c.FileStorage.MaxUploadBytes = 0
	if err := c.Validate(); err == nil {
		t.Fatal("上传上限为 0 应被拒绝")
	}

	c = validConfig()
	c.FileStorage.MaxUploadBytes = maxUploadBytesLimit + 1
	if err := c.Validate(); err == nil {
		t.Fatal("上传上限超过 1GiB 应被拒绝")
	}

	c = validConfig()
	c.FileStorage.PurgeRetentionHours = 0
	if err := c.Validate(); err == nil {
		t.Fatal("清理保留期为零应被拒绝")
	}

	c = validConfig()
	c.FileStorage.PurgeRetentionHours = maxPurgeRetentionHours + 1
	if err := c.Validate(); err == nil {
		t.Fatal("清理保留期超过硬上限应被拒绝")
	}

	c = validConfig()
	c.FileStorage.PurgeIntervalMinutes = 0
	if err := c.Validate(); err == nil {
		t.Fatal("清理间隔为零应被拒绝")
	}

	c = validConfig()
	c.FileStorage.PurgeIntervalMinutes = maxPurgeIntervalMinutes + 1
	if err := c.Validate(); err == nil {
		t.Fatal("清理间隔超过硬上限应被拒绝")
	}

	c = validConfig()
	c.FileStorage.ChunkSizeBytes = minChunkSizeBytes - 1
	if err := c.Validate(); err == nil {
		t.Fatal("分片大小低于 1MiB 应被拒绝")
	}

	c = validConfig()
	c.FileStorage.ChunkSizeBytes = maxChunkSizeBytes + 1
	if err := c.Validate(); err == nil {
		t.Fatal("分片大小超过 64MiB 应被拒绝")
	}

	c = validConfig()
	c.FileStorage.UploadSessionTTLHours = 0
	if err := c.Validate(); err == nil {
		t.Fatal("会话有效期为零应被拒绝")
	}

	c = validConfig()
	c.FileStorage.UploadSessionTTLHours = maxUploadSessionTTLHours + 1
	if err := c.Validate(); err == nil {
		t.Fatal("会话有效期超过硬上限应被拒绝")
	}

	c = validConfig()
	c.FileStorage.UploadCleanupIntervalMinutes = 0
	if err := c.Validate(); err == nil {
		t.Fatal("会话清理间隔为零应被拒绝")
	}

	c = validConfig()
	c.FileStorage.UploadCleanupIntervalMinutes = maxUploadCleanupIntervalMinutes + 1
	if err := c.Validate(); err == nil {
		t.Fatal("会话清理间隔超过硬上限应被拒绝")
	}
}

func TestFileStoragePurgeDurations(t *testing.T) {
	c := validConfig()
	if got := c.FileStorage.PurgeRetention(); got != 168*time.Hour {
		t.Fatalf("保留期换算异常: %v", got)
	}
	if got := c.FileStorage.PurgeInterval(); got != 60*time.Minute {
		t.Fatalf("清理间隔换算异常: %v", got)
	}
}

func TestValidateRejectsMaxBytesBelowUploadLimit(t *testing.T) {
	c := validConfig()
	c.MaxBytes = c.FileStorage.MaxUploadBytes - 1
	if err := c.Validate(); err == nil {
		t.Fatal("HTTP MaxBytes 小于上传上限应被拒绝")
	}

	c = validConfig()
	c.MaxBytes = c.FileStorage.MaxUploadBytes
	if err := c.Validate(); err != nil {
		t.Fatalf("HTTP MaxBytes 等于上传上限应通过: %v", err)
	}
}

func TestFileStorageNormalizedRootDir(t *testing.T) {
	c := validConfig()
	if got := c.FileStorage.NormalizedRootDir(); got == "" || got != filepath.Clean("./data/files") {
		t.Fatalf("根目录规范化结果异常: %q", got)
	}
}

func TestLoadFailsWithoutSecret(t *testing.T) {
	path := writeConfigFile(t)
	os.Unsetenv("AGGRELAY_DB_PASSWORD")
	os.Unsetenv("AGGRELAY_REDIS_PASSWORD")
	t.Setenv("AGGRELAY_REDIS_PASSWORD", "redis-secret")
	t.Setenv("AGGRELAY_JWT_SECRET", strings.Repeat("j", 32))

	if _, err := Load(path); err == nil {
		t.Fatal("缺少数据库密码环境变量时应加载失败")
	}
}

func writeConfigFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "aggrelay-api.yaml")
	content := `Name: aggrelay-api
Host: 127.0.0.1
Port: 8080
Mode: pro
Timeout: 20000
MaxConns: 128
MaxBytes: 104857600
Database:
  Host: 127.0.0.1
  Port: 6432
  Name: aggrelay
  User: aggrelay_api
  PasswordEnv: AGGRELAY_DB_PASSWORD
  SSLMode: disable
  MaxOpenConns: 32
  MaxIdleConns: 16
  ConnMaxLifetimeSeconds: 1800
  ConnMaxIdleTimeSeconds: 300
  ConnectTimeoutMs: 3000
Redis:
  Host: 127.0.0.1
  Port: 6379
  Username: aggrelay
  PasswordEnv: AGGRELAY_REDIS_PASSWORD
  DialTimeoutMs: 1000
  ReadTimeoutMs: 800
  WriteTimeoutMs: 800
  MaxConcurrent: 64
App:
  ReadHeaderTimeoutMs: 5000
  IdleTimeoutMs: 60000
  MaxHeaderBytes: 32768
  ShutdownTimeoutMs: 25000
Auth:
  JWTSecretEnv: AGGRELAY_JWT_SECRET
  JWTIssuer: aggrelay-api
  JWTAudience: aggrelay-web
  JWTTTLMinutes: 60
RateLimit:
  LoginPerSecond: 5
  LoginBurst: 10
  LoginIdentityPerSecond: 0.2
  LoginIdentityBurst: 5
  MaxKeys: 10000
FileStorage:
  RootDir: ./data/files
  MaxUploadBytes: 104857600
  PurgeRetentionHours: 168
  PurgeIntervalMinutes: 60
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入临时配置失败: %v", err)
	}
	return path
}
