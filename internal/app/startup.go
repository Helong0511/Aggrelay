package app

import (
	"context"
	"os"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/cache"
	"aggrelay/internal/config"
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/storage"
)

// openCache 按适配器建立 Redis 客户端并做非阻塞探活；不可用时降级而不阻断启动。
// registerCloser 必须在成功获得客户端后立即登记，供 New 的统一回滚链逆序释放。
func openCache(cfg *config.Config, adapters config.AdapterConf,
	registerCloser func(func() error),
) (*cache.Client, error) {
	if adapters.Cache == "none" {
		return nil, nil
	}
	client, err := cache.New(cfg.Redis)
	if err != nil {
		return nil, err
	}
	registerCloser(client.Close)
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	if pingErr := client.Ping(pingCtx); pingErr != nil {
		logx.Errorf("Redis 暂不可用，缓存按降级处理: %v", pingErr)
	}
	cancel()
	return client, nil
}

// selectLoginLimiters 按适配器选择本地或 Redis 限流。
// 登录/MFA 使用 Redis 时采用失败关闭，避免多实例 fallback 放大额度。
// IP 限流挡单源爆破；身份限流挡跨 IP 同用户名撞码。
func selectLoginLimiters(cfg *config.Config, adapters config.AdapterConf,
	redisClient *cache.Client,
) (ratelimit.Allowance, ratelimit.Allowance, error) {
	if adapters.Limiter == "local" || redisClient == nil {
		loginLimiter, err := ratelimit.New(cfg.RateLimit.LoginPerSecond,
			cfg.RateLimit.LoginBurst, cfg.RateLimit.MaxKeys)
		if err != nil {
			return nil, nil, err
		}
		identityLimiter, err := ratelimit.New(cfg.RateLimit.LoginIdentityPerSecond,
			cfg.RateLimit.LoginIdentityBurst, cfg.RateLimit.MaxKeys)
		if err != nil {
			return nil, nil, err
		}
		return loginLimiter, identityLimiter, nil
	}
	redisLimiter, err := ratelimit.NewRedis(redisClient, cfg.RateLimit.LoginPerSecond,
		cfg.RateLimit.LoginBurst, cfg.RateLimit.MaxKeys, ratelimit.LoginKeyPrefix)
	if err != nil {
		return nil, nil, err
	}
	identityRedis, err := ratelimit.NewRedis(redisClient, cfg.RateLimit.LoginIdentityPerSecond,
		cfg.RateLimit.LoginIdentityBurst, cfg.RateLimit.MaxKeys, ratelimit.LoginIdentityKeyPrefix)
	if err != nil {
		return nil, nil, err
	}
	return redisLimiter.WithFailureMode(ratelimit.FailureClosed),
		identityRedis.WithFailureMode(ratelimit.FailureClosed), nil
}

// newFileStorage 按适配器构造本地或 S3 兼容共享对象存储。
// 两种实现共享同一 FullStorage 接口：handler 与后台任务无需感知档位差异。
// 本地实现启动时即创建根目录，磁盘不可用快速失败；共享实现不发起网络请求，
// 连通性由启动探活与首次业务请求暴露，配置错误已在 New 中 fail-fast 校验。
func newFileStorage(cfg *config.Config, adapters config.AdapterConf) (storage.FullStorage, error) {
	if adapters.Storage == "object" {
		objCfg := storage.ObjectStorageConfig{
			Endpoint:        cfg.ObjectStorage.Endpoint,
			Region:          cfg.ObjectStorage.Region,
			Bucket:          cfg.ObjectStorage.Bucket,
			PathStyle:       cfg.ObjectStorage.PathStyle,
			TempDir:         cfg.ObjectStorage.TempDir,
			AccessKeyID:     os.Getenv(cfg.ObjectStorage.AccessKeyIDEnv),
			SecretAccessKey: os.Getenv(cfg.ObjectStorage.SecretAccessKeyEnv),
		}
		objStore, err := storage.NewObjectStorage(objCfg)
		if err != nil {
			return nil, err
		}
		logx.Infof("已启用共享对象存储 bucket=%s region=%s pathStyle=%v",
			objCfg.Bucket, objCfg.Region, objCfg.PathStyle)
		return objStore, nil
	}
	return storage.NewLocalStorage(cfg.FileStorage.NormalizedRootDir())
}
