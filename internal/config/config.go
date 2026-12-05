// Package config 负责加载、校验并解析服务配置。
package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/conf"
	"github.com/zeromicro/go-zero/rest"
)

const (
	// maxHTTPConns 与 resource-budget.json 的 concurrency.httpMaxRequests 一致。
	maxHTTPConns = 128
	// maxAPIDBConns 与 resource-budget.json 的 go.apiMaxOpenConns 一致。
	maxAPIDBConns = 32
	// maxRequestBodyBytes 是 HTTP 请求体硬上限，与单次上传硬边界保持一致（1 GiB）。
	// 普通 JSON 接口另有更小的处理器级上限。
	maxRequestBodyBytes = 1 << 30
	// minJWTSecretBytes 与 auth 包的密钥下限保持一致。
	minJWTSecretBytes = 32
	// maxUploadBytesLimit 是单次上传字节上限的硬边界：1 GiB。
	maxUploadBytesLimit = 1 << 30
	// maxPurgeRetentionHours 是已删除文件物理清理保留时长的硬边界：1 年。
	maxPurgeRetentionHours = 8760
	// maxPurgeIntervalMinutes 是物理清理任务运行间隔的硬边界：1 天。
	maxPurgeIntervalMinutes = 1440
	// minChunkSizeBytes 是分片大小的下限：1 MiB。
	minChunkSizeBytes = 1 << 20
	// maxChunkSizeBytes 是分片大小的上限：64 MiB。
	maxChunkSizeBytes = 64 << 20
	// maxUploadSessionTTLHours 是分片上传会话有效期的硬边界：7 天。
	maxUploadSessionTTLHours = 168
	// maxUploadCleanupIntervalMinutes 是分片会话过期清理间隔的硬边界：1 天。
	maxUploadCleanupIntervalMinutes = 1440
)

// Config 是 API 进程的完整配置。
type Config struct {
	rest.RestConf
	Database    DatabaseConf
	Redis       RedisConf
	Auth        AuthConf
	App         AppConf
	RateLimit   RateLimitConf
	FileStorage FileStorageConf
	Webhook     WebhookConf     `json:",optional"`
	EventWorker EventWorkerConf `json:",optional"`
}

// DatabaseConf 描述 PostgreSQL（经 PgBouncer）连接与连接池参数。
type DatabaseConf struct {
	Host                   string `json:",default=127.0.0.1"`
	Port                   int    `json:",default=6432"`
	Name                   string
	User                   string
	PasswordEnv            string `json:",default=AGGRELAY_DB_PASSWORD"`
	SSLMode                string `json:",default=disable"`
	MaxOpenConns           int    `json:",default=32"`
	MaxIdleConns           int    `json:",default=16"`
	ConnMaxLifetimeSeconds int    `json:",default=1800"`
	ConnMaxIdleTimeSeconds int    `json:",default=300"`
	ConnectTimeoutMs       int    `json:",default=3000"`

	password string
}

// RedisConf 描述 Redis 客户端参数。
type RedisConf struct {
	Host           string `json:",default=127.0.0.1"`
	Port           int    `json:",default=6379"`
	Username       string `json:",default=aggrelay"`
	PasswordEnv    string `json:",default=AGGRELAY_REDIS_PASSWORD"`
	DialTimeoutMs  int    `json:",default=1000"`
	ReadTimeoutMs  int    `json:",default=800"`
	WriteTimeoutMs int    `json:",default=800"`
	MaxConcurrent  int    `json:",default=64"`

	password string
}

// AppConf 描述进程级超时、头部限制与并发保护。
type AppConf struct {
	ReadHeaderTimeoutMs int `json:",default=5000"`
	IdleTimeoutMs       int `json:",default=60000"`
	MaxHeaderBytes      int `json:",default=32768"`
	ShutdownTimeoutMs   int `json:",default=25000"`
	// MaxInFlight 是同时执行的 API 请求上限，低于 HTTP 连接上限以便过载时快速拒绝。
	MaxInFlight int `json:",default=64"`
}

// AuthConf 描述 JWT 签发参数，密钥只从环境变量读取。
type AuthConf struct {
	JWTSecretEnv  string `json:",default=AGGRELAY_JWT_SECRET"`
	JWTIssuer     string `json:",default=aggrelay-api"`
	JWTAudience   string `json:",default=aggrelay-web"`
	JWTTTLMinutes int    `json:",default=60"`

	secret string
}

// RateLimitConf 描述进程内限流参数。桶数量上限用于约束内存占用。
type RateLimitConf struct {
	LoginPerSecond float64 `json:",default=5"`
	LoginBurst     int     `json:",default=10"`
	MaxKeys        int     `json:",default=10000"`
}

// WebhookConf 描述外部回调签名校验参数。
// 密钥只从环境变量读取；未设置时回调接口返回 503，不影响其他接口启动。
type WebhookConf struct {
	// SecretEnv 是回调签名密钥的环境变量名。
	SecretEnv string `json:",default=AGGRELAY_WEBHOOK_SECRET"`
	// TimestampToleranceSeconds 是允许的时钟偏差窗口，范围 30～900 秒。
	TimestampToleranceSeconds int `json:",default=300"`

	secret     []byte
	configured bool
}

// FileStorageConf 描述本地文件存储参数。
// 正式对象只落在 RootDir 内，不进入任何静态服务目录。
type FileStorageConf struct {
	// RootDir 是对象存储根目录，为空时拒绝启动。
	RootDir string `json:",default=./data/files"`
	// MaxUploadBytes 是单次上传的字节上限。go-zero 原生 MaxBytes 会先于处理器生效，
	// 因此启动校验要求 HTTP MaxBytes 不小于该值，避免上传被框架提前拒绝。
	MaxUploadBytes int64 `json:",default=104857600"`
	// PurgeRetentionHours 是逻辑删除后保留元数据与对象的时长，到期由后台任务物理清理。
	PurgeRetentionHours int `json:",default=168"`
	// PurgeIntervalMinutes 是后台物理清理任务的运行间隔。
	PurgeIntervalMinutes int `json:",default=60"`
	// ChunkSizeBytes 是分片上传的默认分片大小，范围 1 MiB～64 MiB。
	ChunkSizeBytes int64 `json:",default=8388608"`
	// UploadSessionTTLHours 是分片上传会话的有效期，范围 1～168 小时。
	UploadSessionTTLHours int `json:",default=24"`
	// UploadCleanupIntervalMinutes 是过期分片会话清理任务的运行间隔。
	UploadCleanupIntervalMinutes int `json:",default=60"`
}

// Load 从文件加载配置并解析秘密。
func Load(path string) (*Config, error) {
	var c Config
	if err := conf.Load(path, &c); err != nil {
		return nil, fmt.Errorf("加载配置失败: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := c.resolveSecrets(); err != nil {
		return nil, err
	}
	return &c, nil
}

// LoadDatabase 仅加载并校验数据库配置，供离线引导命令使用。
// 与 Load 不同，它不读取 Redis 与 JWT 秘密，只解析数据库密码环境变量。
func LoadDatabase(path string) (DatabaseConf, error) {
	var c Config
	if err := conf.Load(path, &c); err != nil {
		return DatabaseConf{}, fmt.Errorf("加载配置失败: %w", err)
	}
	if err := c.Database.validate(); err != nil {
		return DatabaseConf{}, err
	}
	password, err := lookupSecret(c.Database.PasswordEnv, "数据库")
	if err != nil {
		return DatabaseConf{}, err
	}
	c.Database.password = password
	return c.Database, nil
}

// Validate 校验结构、取值范围和监听地址边界，不读取环境变量。
func (c *Config) Validate() error {
	if !isLoopbackHost(c.Host) {
		return fmt.Errorf("HTTP Host 必须为回环地址，当前为 %q", c.Host)
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("HTTP Port 超出范围: %d", c.Port)
	}
	if c.MaxConns < 1 || c.MaxConns > maxHTTPConns {
		return fmt.Errorf("HTTP MaxConns 必须在 1..%d 之间，当前为 %d", maxHTTPConns, c.MaxConns)
	}
	if c.MaxBytes < 1 || c.MaxBytes > maxRequestBodyBytes {
		return fmt.Errorf("HTTP MaxBytes 必须在 1..%d 之间，当前为 %d", maxRequestBodyBytes, c.MaxBytes)
	}
	if c.Timeout < 1000 || c.Timeout > 30000 {
		return fmt.Errorf("HTTP Timeout 必须在 1000..30000 毫秒之间，当前为 %d", c.Timeout)
	}
	if err := c.Database.validate(); err != nil {
		return err
	}
	if err := c.Redis.validate(); err != nil {
		return err
	}
	if err := c.Auth.validate(); err != nil {
		return err
	}
	if err := c.RateLimit.validate(); err != nil {
		return err
	}
	if err := c.FileStorage.validate(); err != nil {
		return err
	}
	if err := c.Webhook.validate(); err != nil {
		return err
	}
	c.EventWorker.applyDefaults()
	if err := c.EventWorker.validate(); err != nil {
		return err
	}
	// 原生 MaxBytes 中间件先于路由处理器执行，小于上传上限时会让大文件在业务校验前被拒。
	if c.MaxBytes < c.FileStorage.MaxUploadBytes {
		return fmt.Errorf("HTTP MaxBytes（%d）不能小于 FileStorage MaxUploadBytes（%d），否则上传会被框架提前拒绝",
			c.MaxBytes, c.FileStorage.MaxUploadBytes)
	}
	return c.App.validate()
}

func (d DatabaseConf) validate() error {
	if !isLoopbackHost(d.Host) {
		return fmt.Errorf("数据库 Host 必须为回环地址，当前为 %q", d.Host)
	}
	if d.Port < 1 || d.Port > 65535 {
		return fmt.Errorf("数据库 Port 超出范围: %d", d.Port)
	}
	if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.User) == "" {
		return fmt.Errorf("数据库 Name 和 User 不能为空")
	}
	switch d.SSLMode {
	case "disable", "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("数据库 SSLMode 不受支持: %q", d.SSLMode)
	}
	if d.MaxOpenConns < 1 || d.MaxOpenConns > maxAPIDBConns {
		return fmt.Errorf("数据库 MaxOpenConns 必须在 1..%d 之间，当前为 %d", maxAPIDBConns, d.MaxOpenConns)
	}
	if d.MaxIdleConns < 0 || d.MaxIdleConns > d.MaxOpenConns {
		return fmt.Errorf("数据库 MaxIdleConns 必须在 0..MaxOpenConns 之间")
	}
	if d.ConnMaxLifetimeSeconds < 60 || d.ConnMaxLifetimeSeconds > 3600 {
		return fmt.Errorf("数据库 ConnMaxLifetimeSeconds 必须在 60..3600 之间")
	}
	if d.ConnMaxIdleTimeSeconds < 30 || d.ConnMaxIdleTimeSeconds > 600 {
		return fmt.Errorf("数据库 ConnMaxIdleTimeSeconds 必须在 30..600 之间")
	}
	if d.ConnectTimeoutMs < 500 || d.ConnectTimeoutMs > 10000 {
		return fmt.Errorf("数据库 ConnectTimeoutMs 必须在 500..10000 之间")
	}
	return nil
}

func (r RedisConf) validate() error {
	if !isLoopbackHost(r.Host) {
		return fmt.Errorf("Redis Host 必须为回环地址，当前为 %q", r.Host)
	}
	if r.Port < 1 || r.Port > 65535 {
		return fmt.Errorf("Redis Port 超出范围: %d", r.Port)
	}
	if r.MaxConcurrent < 1 || r.MaxConcurrent > 64 {
		return fmt.Errorf("Redis MaxConcurrent 必须在 1..64 之间，当前为 %d", r.MaxConcurrent)
	}
	for name, value := range map[string]int{
		"DialTimeoutMs":  r.DialTimeoutMs,
		"ReadTimeoutMs":  r.ReadTimeoutMs,
		"WriteTimeoutMs": r.WriteTimeoutMs,
	} {
		if value < 100 || value > 2000 {
			return fmt.Errorf("Redis %s 必须在 100..2000 之间，当前为 %d", name, value)
		}
	}
	return nil
}

func (a AppConf) validate() error {
	if a.ReadHeaderTimeoutMs < 1000 || a.ReadHeaderTimeoutMs > 10000 {
		return fmt.Errorf("App ReadHeaderTimeoutMs 必须在 1000..10000 之间")
	}
	if a.IdleTimeoutMs < 10000 || a.IdleTimeoutMs > 120000 {
		return fmt.Errorf("App IdleTimeoutMs 必须在 10000..120000 之间")
	}
	if a.MaxHeaderBytes < 8192 || a.MaxHeaderBytes > 65536 {
		return fmt.Errorf("App MaxHeaderBytes 必须在 8192..65536 之间")
	}
	if a.ShutdownTimeoutMs < 5000 || a.ShutdownTimeoutMs > 60000 {
		return fmt.Errorf("App ShutdownTimeoutMs 必须在 5000..60000 之间")
	}
	if a.MaxInFlight < 1 || a.MaxInFlight > maxHTTPConns {
		return fmt.Errorf("App MaxInFlight 必须在 1..%d 之间，当前为 %d", maxHTTPConns, a.MaxInFlight)
	}
	return nil
}

func (r RateLimitConf) validate() error {
	if r.LoginPerSecond < 0.1 || r.LoginPerSecond > 100 {
		return fmt.Errorf("RateLimit LoginPerSecond 必须在 0.1..100 之间，当前为 %v", r.LoginPerSecond)
	}
	if r.LoginBurst < 1 || r.LoginBurst > 1000 {
		return fmt.Errorf("RateLimit LoginBurst 必须在 1..1000 之间，当前为 %d", r.LoginBurst)
	}
	if r.MaxKeys < 100 || r.MaxKeys > 100000 {
		return fmt.Errorf("RateLimit MaxKeys 必须在 100..100000 之间，当前为 %d", r.MaxKeys)
	}
	return nil
}

func (f FileStorageConf) validate() error {
	if strings.TrimSpace(f.RootDir) == "" {
		return fmt.Errorf("FileStorage RootDir 不能为空")
	}
	if f.MaxUploadBytes < 1 || f.MaxUploadBytes > maxUploadBytesLimit {
		return fmt.Errorf("FileStorage MaxUploadBytes 必须在 1..%d 之间，当前为 %d", maxUploadBytesLimit, f.MaxUploadBytes)
	}
	if f.PurgeRetentionHours < 1 || f.PurgeRetentionHours > maxPurgeRetentionHours {
		return fmt.Errorf("FileStorage PurgeRetentionHours 必须在 1..%d 之间，当前为 %d",
			maxPurgeRetentionHours, f.PurgeRetentionHours)
	}
	if f.PurgeIntervalMinutes < 1 || f.PurgeIntervalMinutes > maxPurgeIntervalMinutes {
		return fmt.Errorf("FileStorage PurgeIntervalMinutes 必须在 1..%d 之间，当前为 %d",
			maxPurgeIntervalMinutes, f.PurgeIntervalMinutes)
	}
	if f.ChunkSizeBytes < minChunkSizeBytes || f.ChunkSizeBytes > maxChunkSizeBytes {
		return fmt.Errorf("FileStorage ChunkSizeBytes 必须在 %d..%d 之间，当前为 %d",
			minChunkSizeBytes, maxChunkSizeBytes, f.ChunkSizeBytes)
	}
	if f.UploadSessionTTLHours < 1 || f.UploadSessionTTLHours > maxUploadSessionTTLHours {
		return fmt.Errorf("FileStorage UploadSessionTTLHours 必须在 1..%d 之间，当前为 %d",
			maxUploadSessionTTLHours, f.UploadSessionTTLHours)
	}
	if f.UploadCleanupIntervalMinutes < 1 || f.UploadCleanupIntervalMinutes > maxUploadCleanupIntervalMinutes {
		return fmt.Errorf("FileStorage UploadCleanupIntervalMinutes 必须在 1..%d 之间，当前为 %d",
			maxUploadCleanupIntervalMinutes, f.UploadCleanupIntervalMinutes)
	}
	return nil
}

func (a AuthConf) validate() error {
	if strings.TrimSpace(a.JWTIssuer) == "" || strings.TrimSpace(a.JWTAudience) == "" {
		return fmt.Errorf("Auth JWTIssuer 和 JWTAudience 不能为空")
	}
	if a.JWTTTLMinutes < 1 || a.JWTTTLMinutes > 1440 {
		return fmt.Errorf("Auth JWTTTLMinutes 必须在 1..1440 之间，当前为 %d", a.JWTTTLMinutes)
	}
	return nil
}

func (w WebhookConf) validate() error {
	if w.SecretEnv != "" && strings.TrimSpace(w.SecretEnv) == "" {
		return fmt.Errorf("Webhook SecretEnv 不能为空白")
	}
	if w.TimestampToleranceSeconds != 0 &&
		(w.TimestampToleranceSeconds < 30 || w.TimestampToleranceSeconds > 900) {
		return fmt.Errorf("Webhook TimestampToleranceSeconds 必须在 30..900 之间，当前为 %d", w.TimestampToleranceSeconds)
	}
	return nil
}

// EventWorkerConf 描述 Outbox 投递 Worker 的轮询、租约与重试参数。
type EventWorkerConf struct {
	// PollIntervalMs 是轮询间隔，范围 100～60000 毫秒。
	PollIntervalMs int `json:",default=1000"`
	// BatchSize 是单次领取条数，范围 1～100。
	BatchSize int `json:",default=10"`
	// LeaseSeconds 是领取租约，范围 1～3600 秒。
	LeaseSeconds int `json:",default=60"`
	// MaxAttempts 是最大重试次数，范围 1～100。
	MaxAttempts int `json:",default=10"`
	// BackoffBaseSeconds 是指数退避基数，范围 1～60 秒。
	BackoffBaseSeconds int `json:",default=1"`
	// BackoffMaxSeconds 是指数退避上限，范围 1～3600 秒，且不小于基数。
	BackoffMaxSeconds int `json:",default=3600"`
}

// applyDefaults 为未显式设置的字段填充默认值，兼容缺失可选段的配置与直接构造。
func (e *EventWorkerConf) applyDefaults() {
	if e.PollIntervalMs == 0 {
		e.PollIntervalMs = 1000
	}
	if e.BatchSize == 0 {
		e.BatchSize = 10
	}
	if e.LeaseSeconds == 0 {
		e.LeaseSeconds = 60
	}
	if e.MaxAttempts == 0 {
		e.MaxAttempts = 10
	}
	if e.BackoffBaseSeconds == 0 {
		e.BackoffBaseSeconds = 1
	}
	if e.BackoffMaxSeconds == 0 {
		e.BackoffMaxSeconds = 3600
	}
}

func (e EventWorkerConf) validate() error {
	if e.PollIntervalMs < 100 || e.PollIntervalMs > 60000 {
		return fmt.Errorf("EventWorker PollIntervalMs 必须在 100..60000 之间，当前为 %d", e.PollIntervalMs)
	}
	if e.BatchSize < 1 || e.BatchSize > 100 {
		return fmt.Errorf("EventWorker BatchSize 必须在 1..100 之间，当前为 %d", e.BatchSize)
	}
	if e.LeaseSeconds < 1 || e.LeaseSeconds > 3600 {
		return fmt.Errorf("EventWorker LeaseSeconds 必须在 1..3600 之间，当前为 %d", e.LeaseSeconds)
	}
	if e.MaxAttempts < 1 || e.MaxAttempts > 100 {
		return fmt.Errorf("EventWorker MaxAttempts 必须在 1..100 之间，当前为 %d", e.MaxAttempts)
	}
	if e.BackoffBaseSeconds < 1 || e.BackoffBaseSeconds > 60 {
		return fmt.Errorf("EventWorker BackoffBaseSeconds 必须在 1..60 之间，当前为 %d", e.BackoffBaseSeconds)
	}
	if e.BackoffMaxSeconds < e.BackoffBaseSeconds || e.BackoffMaxSeconds > 3600 {
		return fmt.Errorf("EventWorker BackoffMaxSeconds 必须在 Base..3600 之间，当前为 %d", e.BackoffMaxSeconds)
	}
	return nil
}

// PollInterval 返回轮询间隔。
func (e EventWorkerConf) PollInterval() time.Duration {
	return time.Duration(e.PollIntervalMs) * time.Millisecond
}

// Lease 返回领取租约。
func (e EventWorkerConf) Lease() time.Duration { return time.Duration(e.LeaseSeconds) * time.Second }

// BackoffBase 返回退避基数。
func (e EventWorkerConf) BackoffBase() time.Duration {
	return time.Duration(e.BackoffBaseSeconds) * time.Second
}

// BackoffMax 返回退避上限。
func (e EventWorkerConf) BackoffMax() time.Duration {
	return time.Duration(e.BackoffMaxSeconds) * time.Second
}

func (c *Config) resolveSecrets() error {
	password, err := lookupSecret(c.Database.PasswordEnv, "数据库")
	if err != nil {
		return err
	}
	c.Database.password = password

	password, err = lookupSecret(c.Redis.PasswordEnv, "Redis")
	if err != nil {
		return err
	}
	c.Redis.password = password

	jwtSecret, err := lookupSecret(c.Auth.JWTSecretEnv, "JWT")
	if err != nil {
		return err
	}
	if len(jwtSecret) < minJWTSecretBytes {
		return fmt.Errorf("JWT 密钥至少 %d 字节，当前为 %d", minJWTSecretBytes, len(jwtSecret))
	}
	c.Auth.secret = jwtSecret

	// 回调签名密钥可选：未配置时仅回调接口返回 503，不影响其他接口启动。
	webhookSecret := os.Getenv(c.Webhook.secretEnvName())
	if webhookSecret != "" {
		if len(webhookSecret) < 16 {
			return fmt.Errorf("回调签名密钥至少 16 字节，当前为 %d", len(webhookSecret))
		}
		c.Webhook.secret = []byte(webhookSecret)
		c.Webhook.configured = true
	}
	return nil
}

func lookupSecret(env, subject string) (string, error) {
	name := strings.TrimSpace(env)
	if name == "" {
		return "", fmt.Errorf("%s密码环境变量名不能为空", subject)
	}
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s密码环境变量 %s 未设置", subject, name)
	}
	return value, nil
}

// DSN 构造 PostgreSQL 连接串。使用 exec 模式以兼容 PgBouncer transaction 池。
func (d DatabaseConf) DSN() string {
	u := &url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(d.Host, strconv.Itoa(d.Port)),
		Path:   "/" + d.Name,
	}
	if d.password == "" {
		u.User = url.User(d.User)
	} else {
		u.User = url.UserPassword(d.User, d.password)
	}
	query := url.Values{}
	query.Set("sslmode", d.SSLMode)
	query.Set("connect_timeout", strconv.Itoa(int(math.Ceil(float64(d.ConnectTimeoutMs)/1000))))
	// PgBouncer 处于 transaction 池且未启用协议级 prepared statements，
	// 因此禁止 pgx 缓存命名语句。
	query.Set("default_query_exec_mode", "exec")
	query.Set("application_name", "aggrelay-api")
	u.RawQuery = query.Encode()
	return u.String()
}

// Password 返回已解析的数据库密码，仅用于构造连接串。
func (d DatabaseConf) Password() string { return d.password }

// ConnectTimeout 返回数据库连接超时。
func (d DatabaseConf) ConnectTimeout() time.Duration {
	return time.Duration(d.ConnectTimeoutMs) * time.Millisecond
}

// Addr 返回 Redis 地址。
func (r RedisConf) Addr() string { return net.JoinHostPort(r.Host, strconv.Itoa(r.Port)) }

// Password 返回已解析的 Redis 密码。
func (r RedisConf) Password() string { return r.password }

// JWTSecret 返回已解析的 JWT 签名密钥，仅用于构造签发器。
func (a AuthConf) JWTSecret() string { return a.secret }

// JWTTTL 返回访问令牌有效期。
func (a AuthConf) JWTTTL() time.Duration {
	return time.Duration(a.JWTTTLMinutes) * time.Minute
}

// DialTimeout 返回 Redis 建连超时。
func (r RedisConf) DialTimeout() time.Duration {
	return time.Duration(r.DialTimeoutMs) * time.Millisecond
}

// ReadTimeout 返回 Redis 读超时。
func (r RedisConf) ReadTimeout() time.Duration {
	return time.Duration(r.ReadTimeoutMs) * time.Millisecond
}

// WriteTimeout 返回 Redis 写超时。
func (r RedisConf) WriteTimeout() time.Duration {
	return time.Duration(r.WriteTimeoutMs) * time.Millisecond
}

// ReadHeaderTimeout 返回 HTTP 头部读取超时。
func (a AppConf) ReadHeaderTimeout() time.Duration {
	return time.Duration(a.ReadHeaderTimeoutMs) * time.Millisecond
}

// IdleTimeout 返回 HTTP 空闲连接超时。
func (a AppConf) IdleTimeout() time.Duration {
	return time.Duration(a.IdleTimeoutMs) * time.Millisecond
}

// ShutdownTimeout 返回优雅关闭等待上限。
func (a AppConf) ShutdownTimeout() time.Duration {
	return time.Duration(a.ShutdownTimeoutMs) * time.Millisecond
}

// NormalizedRootDir 返回清理后的对象存储根目录路径。
func (f FileStorageConf) NormalizedRootDir() string {
	return filepath.Clean(f.RootDir)
}

// PurgeRetention 返回逻辑删除文件的物理清理保留时长。
func (f FileStorageConf) PurgeRetention() time.Duration {
	return time.Duration(f.PurgeRetentionHours) * time.Hour
}

// PurgeInterval 返回后台物理清理任务的运行间隔。
func (f FileStorageConf) PurgeInterval() time.Duration {
	return time.Duration(f.PurgeIntervalMinutes) * time.Minute
}

// UploadSessionTTL 返回分片上传会话有效期。
func (f FileStorageConf) UploadSessionTTL() time.Duration {
	return time.Duration(f.UploadSessionTTLHours) * time.Hour
}

// UploadCleanupInterval 返回过期分片会话清理任务的运行间隔。
func (f FileStorageConf) UploadCleanupInterval() time.Duration {
	return time.Duration(f.UploadCleanupIntervalMinutes) * time.Minute
}

// Secret 返回已解析的回调签名密钥，未配置时为空。
func (w WebhookConf) Secret() []byte { return w.secret }

// Configured 表示回调签名密钥是否已配置。
func (w WebhookConf) Configured() bool { return w.configured }

// Tolerance 返回允许的回调时间戳偏差窗口。
func (w WebhookConf) Tolerance() time.Duration {
	seconds := w.TimestampToleranceSeconds
	if seconds == 0 {
		seconds = 300
	}
	return time.Duration(seconds) * time.Second
}

// secretEnvName 返回回调密钥环境变量名，空配置时使用默认值。
func (w WebhookConf) secretEnvName() string {
	if strings.TrimSpace(w.SecretEnv) == "" {
		return "AGGRELAY_WEBHOOK_SECRET"
	}
	return strings.TrimSpace(w.SecretEnv)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(strings.TrimSpace(host), "localhost") {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	return ip != nil && ip.IsLoopback()
}
