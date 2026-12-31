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

	"aggrelay/internal/i18n"
	"aggrelay/internal/profile"
)

const (
	// maxHTTPConns 是 L2 档位的 HTTP 并发上限，仅供配置测试断言边界使用。
	// 运行时上限由 profile.Limits.HTTPMaxConns 按档注入，本包不再据此校验，避免把 L2 写死。
	maxHTTPConns = 128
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

	// 配置校验的具名上下限，避免校验逻辑散布裸数值。
	minPort, maxPort                               = 1, 65535
	minHTTPTimeoutMs                               = 1000
	minScheduleIntervalMs, maxScheduleIntervalMs   = 500, 5000
	defaultScheduleIntervalMs                      = 1000
	minConnLifetimeSeconds, maxConnLifetimeSeconds = 60, 3600
	minDBConnectTimeoutMs, maxDBConnectTimeoutMs   = 500, 10000
	minReadHeaderTimeoutMs, maxReadHeaderTimeoutMs = 1000, 10000
	minIdleTimeoutMs, maxIdleTimeoutMs             = 10000, 120000
	minShutdownTimeoutMs, maxShutdownTimeoutMs     = 5000, 60000
	maxLoginBurst                                  = 1000
	minRateLimitKeys, maxRateLimitKeys             = 100, 100000
	maxJWTTTLMinutes                               = 1440
	minPollIntervalMs, maxPollIntervalMs           = 100, 60000
	maxLeaseSeconds, maxBackoffSeconds             = 3600, 3600
	msPerSecond                                    = 1000

	// 网络绑定模式：loopback 保持原始单机安全边界，private/any 供组件分离与集群档位使用。
	bindLoopback = "loopback"
	bindPrivate  = "private"
	bindAny      = "any"
)

// Config 是 API 进程的完整配置。
// Profile 为空时等价于 l2，保证既有配置与调用方无需改动即可保持原始行为。
type Config struct {
	rest.RestConf
	Profile          string            `json:",default=l2"`
	Features         FeatureConf       `json:",optional"`
	Network          NetworkConf       `json:",optional"`
	Adapters         AdapterConf       `json:",optional"`
	API              APIConf           `json:",optional"`
	ObjectStorage    ObjectStorageConf `json:",optional"`
	Database         DatabaseConf
	Redis            RedisConf
	Auth             AuthConf
	App              AppConf
	RateLimit        RateLimitConf
	FileStorage      FileStorageConf
	Webhook          WebhookConf          `json:",optional"`
	EventWorker      EventWorkerConf      `json:",optional"`
	I18n             I18nConf             `json:",optional"`
	ResourceSchedule ResourceScheduleConf `json:",optional"`
}

// ResourceScheduleConf 控制秒级资源动态匹配。省略时默认启用。
type ResourceScheduleConf struct {
	Disabled       bool `json:",default=false"`
	IntervalMs     int  `json:",default=1000"`
	MemoryLimitMiB int  `json:",optional"`
}

// I18nConf 描述多区域适配策略。
// 语言标签遵循 BCP 47，时区必须使用 IANA TZDB 标识（不接受固定偏移量），
// 二者与字符集策略彼此独立，禁止用一个 locale 字段互相推断。
// 零值等价于「zh-CN + en、UTC」，保证既有配置与直接构造的调用方行为不变。
type I18nConf struct {
	// DefaultLanguage 是未匹配 Accept-Language 时的兜底语言。
	DefaultLanguage string `json:",default=zh-CN"`
	// SupportedLanguages 是已内置译文的语言标签；缺省为 zh-CN 与 en。
	// 派生平台追加语言时，必须同时在 i18n.Default() 目录注册译文。
	SupportedLanguages []string `json:",optional"`
	// TimeZone 仅用于面向用户的展示；存储与传输始终为 UTC TIMESTAMPTZ。
	TimeZone string `json:",default=UTC"`
}

// applyDefaults 填充零值，兼容 conf.Load 之外的直接构造路径（如单元测试）。
func (c *I18nConf) applyDefaults() {
	if c.DefaultLanguage == "" {
		c.DefaultLanguage = i18n.DefaultLanguage
	}
	if len(c.SupportedLanguages) == 0 {
		c.SupportedLanguages = []string{i18n.DefaultLanguage, "en"}
	}
	if c.TimeZone == "" {
		c.TimeZone = i18n.DefaultTimeZone
	}
}

// EffectiveI18n 返回填充默认值并校验后的多区域配置，供应用装配层使用。
// 独立暴露是因为 conf.Load 的 default 标签对 optional 切片不生效，
// 且直接构造 Config 的调用方（测试、派生平台）需要得到同样的确定性结果。
func (c *Config) EffectiveI18n() (I18nConf, error) {
	v := c.I18n
	v.applyDefaults()
	if err := v.validate(); err != nil {
		return I18nConf{}, err
	}
	return v, nil
}

func (c I18nConf) validate() error {
	if _, err := i18n.ParseTag(c.DefaultLanguage); err != nil {
		return fmt.Errorf("I18n DefaultLanguage 非法: %w", err)
	}
	if len(c.SupportedLanguages) == 0 {
		return fmt.Errorf("I18n SupportedLanguages 不能为空")
	}
	seen := map[string]bool{}
	for _, lang := range c.SupportedLanguages {
		tag, err := i18n.ParseTag(lang)
		if err != nil {
			return fmt.Errorf("I18n SupportedLanguages 含非法标签 %q: %w", lang, err)
		}
		if seen[tag] {
			return fmt.Errorf("I18n SupportedLanguages 含重复标签 %q", lang)
		}
		seen[tag] = true
	}
	defaultTag, _ := i18n.ParseTag(c.DefaultLanguage)
	if !seen[defaultTag] {
		return fmt.Errorf("I18n SupportedLanguages 必须包含 DefaultLanguage %q", c.DefaultLanguage)
	}
	if _, err := i18n.ParseTimeZone(c.TimeZone); err != nil {
		return fmt.Errorf("I18n TimeZone 非法: %w", err)
	}
	return nil
}

// FeatureConf 用指针区分「未设置（继承档位默认）」与「显式关闭」。
type FeatureConf struct {
	Registration  *bool `json:",optional"`
	Files         *bool `json:",optional"`
	ChunkedUpload *bool `json:",optional"`
	Tasks         *bool `json:",optional"`
	Events        *bool `json:",optional"`
	Webhooks      *bool `json:",optional"`
	Notifications *bool `json:",optional"`
}

// APIConf 承载「破坏性数据契约变更」的灰度开关。两项默认均为 false，
// 保证既有配置无需改动即可保持 {code,message} 与宽松 JSON 解析的原有行为。
// 启用前须按 ADR 完成客户端告知与逐端点验证，不得在现网一次性切换。
type APIConf struct {
	// ProblemDetails 启用 RFC 9457 application/problem+json 错误响应（B-01）。
	ProblemDetails bool `json:",default=false"`
	// StrictJSON 启用未知字段拒绝、空体区分与尾随数据检查（B-03）。
	StrictJSON bool `json:",default=false"`
}

// ObjectStorageConf 描述 S3 兼容共享对象存储（Adapters.Storage=object）的连接参数。
// 凭据不写入配置文件：只声明环境变量名，由应用装配时从受控进程环境读取，
// 避免密钥进入版本库、配置模板或进程命令行。
type ObjectStorageConf struct {
	Endpoint           string `json:",optional"`
	Region             string `json:",optional"`
	Bucket             string `json:",optional"`
	PathStyle          bool   `json:",default=true"`
	TempDir            string `json:",optional"`
	AccessKeyIDEnv     string `json:",default=AGGRELAY_OBJECT_ACCESS_KEY_ID"`
	SecretAccessKeyEnv string `json:",default=AGGRELAY_OBJECT_SECRET_ACCESS_KEY"`
}

// ValidateObjectStorage 在共享对象存储档位下校验必填项，缺一项都在启动阶段明确失败。
func (c ObjectStorageConf) ValidateObjectStorage() error {
	// 固定校验顺序，保证错误信息稳定可断言，也便于运维按提示逐项补齐。
	fields := []struct {
		name  string
		value string
	}{
		{"Endpoint", c.Endpoint},
		{"Region", c.Region},
		{"Bucket", c.Bucket},
		{"AccessKeyIDEnv", c.AccessKeyIDEnv},
		{"SecretAccessKeyEnv", c.SecretAccessKeyEnv},
	}
	for _, field := range fields {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("ObjectStorage.%s 不能为空", field.name)
		}
	}
	if !strings.HasPrefix(strings.ToLower(c.Endpoint), "https://") {
		return fmt.Errorf("ObjectStorage.Endpoint 必须使用 https: %q", c.Endpoint)
	}
	return nil
}

// NetworkConf 控制监听地址与依赖地址的网络边界。
// BindMode: loopback（默认，仅回环）| private（回环 + RFC1918）| any（任意合法主机）。
type NetworkConf struct {
	BindMode string `json:",default=loopback"`
}

// AdapterConf 声明可替换的适配器实现。
// 取值受 validateAdapters 约束，未实现的适配器必须在启动阶段明确拒绝，不得静默退化为单机行为。
type AdapterConf struct {
	Storage           string `json:",default=local"`
	Cache             string `json:",default=redis-single"`
	Limiter           string `json:",default=redis"`
	Database          string `json:",default=single"`
	WorkerCoordinator string `json:",default=none"`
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
	// 读副本为可选配置；未设置时读写都走主库。
	ReadHost string `json:",optional"`
	ReadPort int    `json:",optional"`
	ReadName string `json:",optional"`

	password string
}

// RedisConf 描述 Redis 客户端参数。
// Mode: single | sentinel | cluster；Addrs 在 sentinel/cluster 模式下必填。
type RedisConf struct {
	Host           string   `json:",default=127.0.0.1"`
	Port           int      `json:",default=6379"`
	Username       string   `json:",default=aggrelay"`
	PasswordEnv    string   `json:",default=AGGRELAY_REDIS_PASSWORD"`
	DialTimeoutMs  int      `json:",default=1000"`
	ReadTimeoutMs  int      `json:",default=800"`
	WriteTimeoutMs int      `json:",default=800"`
	MaxConcurrent  int      `json:",default=64"`
	Mode           string   `json:",default=single"`
	Addrs          []string `json:",optional"`
	MasterName     string   `json:",optional"`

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
	// AnonymizeOnClose 为 true 时，确认注销会脱敏联系信息并替换密码哈希（默认 false）。
	AnonymizeOnClose bool `json:",optional"`

	secret string
}

// RateLimitConf 描述进程内限流参数。桶数量上限用于约束内存占用。
// Login* 按客户端 IP 限流；LoginIdentity* 按租户+用户名限流，用于跨 IP 撞码防护。
type RateLimitConf struct {
	LoginPerSecond         float64 `json:",default=5"`
	LoginBurst             int     `json:",default=10"`
	LoginIdentityPerSecond float64 `json:",default=0.2"`
	LoginIdentityBurst     int     `json:",default=5"`
	MaxKeys                int     `json:",default=10000"`
}

// WebhookConf 描述外部回调签名校验参数。
// 密钥只从环境变量读取；未设置时回调接口返回 503，不影响其他接口启动。
// PreviousSecretEnv 可选，用于轮换窗口内同时接受新旧密钥签名。
type WebhookConf struct {
	// SecretEnv 是回调签名密钥的环境变量名。
	SecretEnv string `json:",default=AGGRELAY_WEBHOOK_SECRET"`
	// PreviousSecretEnv 是轮换期旧密钥环境变量名；空则不启用双密钥校验。
	PreviousSecretEnv string `json:",optional"`
	// TimestampToleranceSeconds 是允许的时钟偏差窗口，范围 30～900 秒。
	TimestampToleranceSeconds int `json:",default=300"`

	secret         []byte
	previousSecret []byte
	configured     bool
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
	def, err := c.EffectiveProfile()
	if err != nil {
		return DatabaseConf{}, err
	}
	if err := c.Database.validate(c.allowRemoteDependencies(), def.Limits.APIDBMaxOpenConns); err != nil {
		return DatabaseConf{}, err
	}
	password, err := lookupSecret(c.Database.PasswordEnv, "数据库")
	if err != nil {
		return DatabaseConf{}, err
	}
	c.Database.password = password
	return c.Database, nil
}

// EffectiveProfile 返回当前档位定义；Profile 为空时等价于 l2。
func (c *Config) EffectiveProfile() (profile.Definition, error) {
	return profile.Get(c.Profile)
}

// EffectiveFeatures 在档位默认功能集上应用显式覆盖，并校验功能依赖。
func (c *Config) EffectiveFeatures() (profile.Features, error) {
	def, err := c.EffectiveProfile()
	if err != nil {
		return profile.Features{}, err
	}
	f := def.Features
	apply := func(target *bool, override *bool) {
		if override != nil {
			*target = *override
		}
	}
	apply(&f.Registration, c.Features.Registration)
	apply(&f.Files, c.Features.Files)
	apply(&f.ChunkedUpload, c.Features.ChunkedUpload)
	apply(&f.Tasks, c.Features.Tasks)
	apply(&f.Events, c.Features.Events)
	apply(&f.Webhooks, c.Features.Webhooks)
	apply(&f.Notifications, c.Features.Notifications)
	if f.ChunkedUpload && !f.Files {
		return profile.Features{}, fmt.Errorf("Features.ChunkedUpload 依赖 Features.Files，不能单独启用")
	}
	if f.Notifications && !f.Events {
		return profile.Features{}, fmt.Errorf("Features.Notifications 依赖 Features.Events，不能单独启用")
	}
	return f, nil
}

// EffectiveAdapters 返回规范化并校验过的适配器选择。
func (c *Config) EffectiveAdapters() (AdapterConf, error) {
	norm := func(value, fallback string) string {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			return fallback
		}
		return value
	}
	a := AdapterConf{
		Storage:           norm(c.Adapters.Storage, "local"),
		Cache:             norm(c.Adapters.Cache, "redis-single"),
		Limiter:           norm(c.Adapters.Limiter, "redis"),
		Database:          norm(c.Adapters.Database, "single"),
		WorkerCoordinator: norm(c.Adapters.WorkerCoordinator, "none"),
	}
	check := func(name, value string, allowed ...string) error {
		for _, candidate := range allowed {
			if value == candidate {
				return nil
			}
		}
		return fmt.Errorf("Adapters.%s 取值 %q 不受支持，可选: %s",
			name, value, strings.Join(allowed, ", "))
	}
	if err := check("Storage", a.Storage, "local", "object"); err != nil {
		return a, err
	}
	if err := check("Cache", a.Cache, "none", "redis-single", "redis-sentinel", "redis-cluster"); err != nil {
		return a, err
	}
	if err := check("Limiter", a.Limiter, "local", "redis"); err != nil {
		return a, err
	}
	if err := check("Database", a.Database, "single", "readwrite-split"); err != nil {
		return a, err
	}
	if err := check("WorkerCoordinator", a.WorkerCoordinator, "none", "pg-advisory"); err != nil {
		return a, err
	}
	if a.Cache == "none" && a.Limiter == "redis" {
		return a, fmt.Errorf("Adapters.Cache=none 时 Adapters.Limiter 必须为 local")
	}
	if a.Database == "readwrite-split" &&
		(strings.TrimSpace(c.Database.ReadHost) == "" || c.Database.ReadPort < 1) {
		return a, fmt.Errorf("Adapters.Database=readwrite-split 时必须配置 Database.ReadHost 与 ReadPort")
	}
	return a, nil
}

// allowRemoteDependencies 决定数据库与 Redis 是否允许非回环地址。
// L3/L4 档位自动放开；L1/L2 也可通过 Network.BindMode 显式放开。
func (c *Config) allowRemoteDependencies() bool {
	def, err := c.EffectiveProfile()
	if err != nil {
		return false
	}
	return def.AllowRemoteDependencies || c.Network.normalized() != bindLoopback
}

// Validate 校验结构、取值范围和网络边界，不读取环境变量。
// 并发、连接数与请求体上限由当前档位 Limits 注入，空档位等价于原始 L2 预算；
// 上传、分片、清理周期等业务硬边界仍由本包常量约束，与档位无关。
func (c *Config) Validate() error {
	def, err := c.EffectiveProfile()
	if err != nil {
		return err
	}
	limits := def.Limits
	if err := c.validateHTTPHost(); err != nil {
		return err
	}
	if c.Port < minPort || c.Port > maxPort {
		return fmt.Errorf("HTTP Port 超出范围: %d", c.Port)
	}
	if c.MaxConns < 1 || c.MaxConns > limits.HTTPMaxConns {
		return fmt.Errorf("HTTP MaxConns 必须在 1..%d 之间（档位 %s），当前为 %d",
			limits.HTTPMaxConns, def.Name, c.MaxConns)
	}
	if c.MaxBytes < 1 || c.MaxBytes > limits.MaxRequestBodyBytes {
		return fmt.Errorf("HTTP MaxBytes 必须在 1..%d 之间，当前为 %d", limits.MaxRequestBodyBytes, c.MaxBytes)
	}
	if c.Timeout < minHTTPTimeoutMs || c.Timeout > int64(limits.HTTPTimeoutMaxMs) {
		return fmt.Errorf("HTTP Timeout 必须在 1000..%d 毫秒之间（档位 %s），当前为 %d",
			limits.HTTPTimeoutMaxMs, def.Name, c.Timeout)
	}
	allowRemote := c.allowRemoteDependencies()
	if err := c.Database.validate(allowRemote, limits.APIDBMaxOpenConns); err != nil {
		return err
	}
	if err := c.Redis.validate(allowRemote, limits.RedisMaxConcurrent); err != nil {
		return err
	}
	if err := c.Auth.validate(); err != nil {
		return err
	}
	if err := c.RateLimit.validate(); err != nil {
		return err
	}
	if c.ResourceSchedule.IntervalMs == 0 {
		c.ResourceSchedule.IntervalMs = defaultScheduleIntervalMs
	}
	if c.ResourceSchedule.IntervalMs < minScheduleIntervalMs || c.ResourceSchedule.IntervalMs > maxScheduleIntervalMs {
		return fmt.Errorf("ResourceSchedule IntervalMs 必须在 500..5000 之间，当前为 %d", c.ResourceSchedule.IntervalMs)
	}
	if c.ResourceSchedule.MemoryLimitMiB < 0 || c.ResourceSchedule.MemoryLimitMiB > 65536 {
		return fmt.Errorf("ResourceSchedule MemoryLimitMiB 超出范围")
	}
	if err := c.FileStorage.validate(); err != nil {
		return err
	}
	if err := c.Webhook.validate(); err != nil {
		return err
	}
	if _, err := c.EffectiveFeatures(); err != nil {
		return err
	}
	if _, err := c.EffectiveAdapters(); err != nil {
		return err
	}
	c.EventWorker.applyDefaults()
	if err := c.EventWorker.validate(); err != nil {
		return err
	}
	c.I18n.applyDefaults()
	if err := c.I18n.validate(); err != nil {
		return err
	}
	// 原生 MaxBytes 中间件先于路由处理器执行，小于上传上限时会让大文件在业务校验前被拒。
	if c.MaxBytes < c.FileStorage.MaxUploadBytes {
		return fmt.Errorf("HTTP MaxBytes（%d）不能小于 FileStorage MaxUploadBytes（%d），否则上传会被框架提前拒绝",
			c.MaxBytes, c.FileStorage.MaxUploadBytes)
	}
	return c.App.validate(limits.MaxInFlight)
}

func (d DatabaseConf) validate(allowRemote bool, maxOpen int) error {
	if err := validateDependencyHost(d.Host, "数据库", allowRemote); err != nil {
		return err
	}
	if d.Port < minPort || d.Port > maxPort {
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
	if d.MaxOpenConns < 1 || d.MaxOpenConns > maxOpen {
		return fmt.Errorf("数据库 MaxOpenConns 必须在 1..%d 之间，当前为 %d", maxOpen, d.MaxOpenConns)
	}
	if d.MaxIdleConns < 0 || d.MaxIdleConns > d.MaxOpenConns {
		return fmt.Errorf("数据库 MaxIdleConns 必须在 0..MaxOpenConns 之间")
	}
	if d.ConnMaxLifetimeSeconds < minConnLifetimeSeconds || d.ConnMaxLifetimeSeconds > maxConnLifetimeSeconds {
		return fmt.Errorf("数据库 ConnMaxLifetimeSeconds 必须在 60..3600 之间")
	}
	if d.ConnMaxIdleTimeSeconds < 30 || d.ConnMaxIdleTimeSeconds > 600 {
		return fmt.Errorf("数据库 ConnMaxIdleTimeSeconds 必须在 30..600 之间")
	}
	if d.ConnectTimeoutMs < minDBConnectTimeoutMs || d.ConnectTimeoutMs > maxDBConnectTimeoutMs {
		return fmt.Errorf("数据库 ConnectTimeoutMs 必须在 500..10000 之间")
	}
	return nil
}

func (r RedisConf) validate(allowRemote bool, maxConcurrent int) error {
	mode := r.normalizedMode()
	switch mode {
	case "single":
		if err := validateDependencyHost(r.Host, "Redis", allowRemote); err != nil {
			return err
		}
	case "sentinel", "cluster":
		if len(r.Addrs) == 0 {
			return fmt.Errorf("Redis Mode=%s 时必须提供 Addrs", mode)
		}
		for _, addr := range r.Addrs {
			host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
			if err != nil {
				return fmt.Errorf("Redis Addrs 元素 %q 必须是 host:port 形式: %w", addr, err)
			}
			if allowRemote {
				if !validEndpointHost(host) {
					return fmt.Errorf("Redis Addrs 元素 %q 主机不合法", addr)
				}
			} else if !isLoopbackHost(host) {
				return fmt.Errorf("Redis Addrs 元素 %q 必须为回环地址（当前档位不允许远程依赖）", addr)
			}
		}
	default:
		return fmt.Errorf("Redis Mode %q 不受支持，可选: single, sentinel, cluster", mode)
	}
	if mode == "sentinel" && strings.TrimSpace(r.MasterName) == "" {
		return fmt.Errorf("Redis Mode=sentinel 时必须提供 MasterName")
	}
	if r.Port < minPort || r.Port > maxPort {
		return fmt.Errorf("Redis Port 超出范围: %d", r.Port)
	}
	if r.MaxConcurrent < 1 || r.MaxConcurrent > maxConcurrent {
		return fmt.Errorf("Redis MaxConcurrent 必须在 1..%d 之间，当前为 %d", maxConcurrent, r.MaxConcurrent)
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

func (a AppConf) validate(maxInFlight int) error {
	if a.ReadHeaderTimeoutMs < minReadHeaderTimeoutMs || a.ReadHeaderTimeoutMs > maxReadHeaderTimeoutMs {
		return fmt.Errorf("App ReadHeaderTimeoutMs 必须在 1000..10000 之间")
	}
	if a.IdleTimeoutMs < minIdleTimeoutMs || a.IdleTimeoutMs > maxIdleTimeoutMs {
		return fmt.Errorf("App IdleTimeoutMs 必须在 10000..120000 之间")
	}
	if a.MaxHeaderBytes < 8192 || a.MaxHeaderBytes > 65536 {
		return fmt.Errorf("App MaxHeaderBytes 必须在 8192..65536 之间")
	}
	if a.ShutdownTimeoutMs < minShutdownTimeoutMs || a.ShutdownTimeoutMs > maxShutdownTimeoutMs {
		return fmt.Errorf("App ShutdownTimeoutMs 必须在 5000..60000 之间")
	}
	if a.MaxInFlight < 1 || a.MaxInFlight > maxInFlight {
		return fmt.Errorf("App MaxInFlight 必须在 1..%d 之间，当前为 %d", maxInFlight, a.MaxInFlight)
	}
	return nil
}

func (r RateLimitConf) validate() error {
	if r.LoginPerSecond < 0.1 || r.LoginPerSecond > 100 {
		return fmt.Errorf("RateLimit LoginPerSecond 必须在 0.1..100 之间，当前为 %v", r.LoginPerSecond)
	}
	if r.LoginBurst < minPort || r.LoginBurst > maxLoginBurst {
		return fmt.Errorf("RateLimit LoginBurst 必须在 1..1000 之间，当前为 %d", r.LoginBurst)
	}
	if r.LoginIdentityPerSecond < 0.05 || r.LoginIdentityPerSecond > 10 {
		return fmt.Errorf("RateLimit LoginIdentityPerSecond 必须在 0.05..10 之间，当前为 %v", r.LoginIdentityPerSecond)
	}
	if r.LoginIdentityBurst < 1 || r.LoginIdentityBurst > 100 {
		return fmt.Errorf("RateLimit LoginIdentityBurst 必须在 1..100 之间，当前为 %d", r.LoginIdentityBurst)
	}
	if r.MaxKeys < minRateLimitKeys || r.MaxKeys > maxRateLimitKeys {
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
	if a.JWTTTLMinutes < minPort || a.JWTTTLMinutes > maxJWTTTLMinutes {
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
		e.PollIntervalMs = defaultScheduleIntervalMs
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
		e.BackoffMaxSeconds = maxBackoffSeconds
	}
}

func (e EventWorkerConf) validate() error {
	if e.PollIntervalMs < minPollIntervalMs || e.PollIntervalMs > maxPollIntervalMs {
		return fmt.Errorf("EventWorker PollIntervalMs 必须在 100..60000 之间，当前为 %d", e.PollIntervalMs)
	}
	if e.BatchSize < 1 || e.BatchSize > 100 {
		return fmt.Errorf("EventWorker BatchSize 必须在 1..100 之间，当前为 %d", e.BatchSize)
	}
	if e.LeaseSeconds < minPort || e.LeaseSeconds > maxLeaseSeconds {
		return fmt.Errorf("EventWorker LeaseSeconds 必须在 1..3600 之间，当前为 %d", e.LeaseSeconds)
	}
	if e.MaxAttempts < 1 || e.MaxAttempts > 100 {
		return fmt.Errorf("EventWorker MaxAttempts 必须在 1..100 之间，当前为 %d", e.MaxAttempts)
	}
	if e.BackoffBaseSeconds < 1 || e.BackoffBaseSeconds > 60 {
		return fmt.Errorf("EventWorker BackoffBaseSeconds 必须在 1..60 之间，当前为 %d", e.BackoffBaseSeconds)
	}
	if e.BackoffMaxSeconds < e.BackoffBaseSeconds || e.BackoffMaxSeconds > maxBackoffSeconds {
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

	adapters, err := c.EffectiveAdapters()
	if err != nil {
		return err
	}
	// Cache=none 时根本不会创建 Redis 客户端，不应再要求 Redis 密码环境变量。
	if adapters.Cache != "none" {
		password, err = lookupSecret(c.Redis.PasswordEnv, "Redis")
		if err != nil {
			return err
		}
		c.Redis.password = password
	}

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
	if prevName := strings.TrimSpace(c.Webhook.PreviousSecretEnv); prevName != "" {
		prev := os.Getenv(prevName)
		if prev != "" {
			if len(prev) < 16 {
				return fmt.Errorf("回调轮换旧密钥至少 16 字节，当前为 %d", len(prev))
			}
			c.Webhook.previousSecret = []byte(prev)
		}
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
	query.Set("connect_timeout", strconv.Itoa(int(math.Ceil(float64(d.ConnectTimeoutMs)/msPerSecond))))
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

// PreviousSecret 返回轮换窗口内的旧回调签名密钥，未配置时为空。
func (w WebhookConf) PreviousSecret() []byte { return w.previousSecret }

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

// normalized 返回规范化的网络绑定模式；空值等价于 loopback。
func (n NetworkConf) normalized() string {
	mode := strings.ToLower(strings.TrimSpace(n.BindMode))
	if mode == "" {
		return bindLoopback
	}
	return mode
}

// normalizedMode 返回规范化的 Redis 部署模式；空值等价于 single。
func (r RedisConf) normalizedMode() string {
	mode := strings.ToLower(strings.TrimSpace(r.Mode))
	if mode == "" {
		return "single"
	}
	return mode
}

// Addresses 返回 Redis 节点地址列表；single 模式使用 Host:Port。
func (r RedisConf) Addresses() []string {
	if r.normalizedMode() != "single" && len(r.Addrs) > 0 {
		out := make([]string, 0, len(r.Addrs))
		for _, addr := range r.Addrs {
			out = append(out, strings.TrimSpace(addr))
		}
		return out
	}
	return []string{r.Addr()}
}

// ReadDSN 构造读副本连接串；未配置读副本时返回空串，由调用方回退主库。
func (d DatabaseConf) ReadDSN() string {
	if strings.TrimSpace(d.ReadHost) == "" || d.ReadPort < 1 {
		return ""
	}
	name := strings.TrimSpace(d.ReadName)
	if name == "" {
		name = d.Name
	}
	u := &url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(d.ReadHost, strconv.Itoa(d.ReadPort)),
		Path:   "/" + name,
	}
	if d.password == "" {
		u.User = url.User(d.User)
	} else {
		u.User = url.UserPassword(d.User, d.password)
	}
	query := url.Values{}
	query.Set("sslmode", d.SSLMode)
	query.Set("connect_timeout", strconv.Itoa(int(math.Ceil(float64(d.ConnectTimeoutMs)/msPerSecond))))
	query.Set("default_query_exec_mode", "exec")
	query.Set("application_name", "aggrelay-api-reader")
	u.RawQuery = query.Encode()
	return u.String()
}

// validateHTTPHost 按 Network.BindMode 校验 HTTP 监听地址。
func (c *Config) validateHTTPHost() error {
	mode := c.Network.normalized()
	switch mode {
	case bindLoopback:
		if !isLoopbackHost(c.Host) {
			return fmt.Errorf("HTTP Host 必须为回环地址，当前为 %q（可通过 Network.BindMode 放开）", c.Host)
		}
	case bindPrivate:
		if !isLoopbackHost(c.Host) && !isPrivateHost(c.Host) {
			return fmt.Errorf("HTTP Host 在 private 模式下必须为回环或 RFC1918 地址，当前为 %q", c.Host)
		}
	case bindAny:
		if !validEndpointHost(c.Host) {
			return fmt.Errorf("HTTP Host 不是合法主机地址: %q", c.Host)
		}
	default:
		return fmt.Errorf("Network.BindMode %q 不受支持，可选: loopback, private, any", mode)
	}
	return nil
}

// validateDependencyHost 校验数据库与 Redis 的地址边界。
func validateDependencyHost(host, subject string, allowRemote bool) error {
	if !allowRemote {
		if !isLoopbackHost(host) {
			return fmt.Errorf("%s Host 必须为回环地址，当前为 %q（可通过档位或 Network.BindMode 放开）",
				subject, host)
		}
		return nil
	}
	if !validEndpointHost(host) {
		return fmt.Errorf("%s Host 不是合法主机地址: %q", subject, host)
	}
	return nil
}

// validEndpointHost 接受 IPv4/IPv6 字面量与 DNS 主机名。
func validEndpointHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "" || len(h) > 253 {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return true
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

// isPrivateHost 判断是否为 RFC1918/ULA 私有地址或通配监听地址。
func isPrivateHost(host string) bool {
	h := strings.TrimSpace(host)
	if h == "0.0.0.0" || h == "::" || h == "[::]" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsPrivate()
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(strings.TrimSpace(host), "localhost") {
		return true
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	return ip != nil && ip.IsLoopback()
}
