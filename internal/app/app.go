// Package app 组装配置、日志、连接池、HTTP 服务与关闭顺序。
//
// 装配按「档位 Profile + 功能集 Features + 适配器 Adapters」驱动：
// 同一套模块代码，通过配置裁剪出 L1～L4 不同形态，默认（空配置）等价于原始 L2 全功能基线。
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest"

	"aggrelay/internal/api"
	"aggrelay/internal/apiregistry"
	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
	"aggrelay/internal/cache"
	"aggrelay/internal/config"
	"aggrelay/internal/coordinator"
	"aggrelay/internal/coreversion"
	"aggrelay/internal/db"
	"aggrelay/internal/event"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/fileretention"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/modules/builtin"
	"aggrelay/internal/modules/telegram"
	"aggrelay/internal/notify"
	"aggrelay/internal/platform/module"
	"aggrelay/internal/platform/versioncheck"
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/rbac"
	"aggrelay/internal/registration"
	"aggrelay/internal/resload"
	"aggrelay/internal/scheduler"
	"aggrelay/internal/storage"
	"aggrelay/internal/sysconfig"
	"aggrelay/internal/task"
	"aggrelay/internal/tenant"
	"aggrelay/internal/upload"
	"aggrelay/internal/user"
	"aggrelay/internal/userlife"
	"aggrelay/internal/userx"
	"aggrelay/internal/webhook"
)

// stopper 抽象 HTTP 服务的关闭能力，便于测试关闭顺序。
type stopper interface {
	Shutdown(ctx context.Context) error
}

// closer 抽象可关闭资源。
type closer interface {
	Close() error
}

// resourceCloser 把释放函数适配为 closer。
type resourceCloser func() error

// Close 实现 closer 接口，执行构造时传入的释放函数。
func (f resourceCloser) Close() error { return f() }

// App 持有进程内全部长生命周期资源。
type App struct {
	cfg         *config.Config
	server      *rest.Server
	httpSrv     stopper
	cache       closer
	database    closer
	stopCleanup context.CancelFunc
	modules     *module.Registry
	enabledMods []string
	moduleGate  *module.Gate
	// background 跟踪全部后台协程。关闭时先取消 cleanupCtx 再 Wait；
	// 等待超过 ShutdownTimeout 会记录错误并继续释放缓存与数据库连接池，避免永远阻塞。
	background sync.WaitGroup
}

// New 按档位与功能集初始化连接池、缓存客户端与路由。数据库不可用时快速失败。
func New(cfg *config.Config) (*App, error) {
	def, err := cfg.EffectiveProfile()
	if err != nil {
		return nil, err
	}
	features, err := cfg.EffectiveFeatures()
	if err != nil {
		return nil, err
	}
	adapters, err := cfg.EffectiveAdapters()
	if err != nil {
		return nil, err
	}
	// 破坏性数据契约变更按配置灰度：默认关闭时错误响应与 JSON 解析行为与存量完全一致。
	// 启用前须按 docs/architecture/ADR-001-数据契约灰度迁移.md 完成客户端告知与逐端点验证。
	httpx.SetProblemDetailsEnabled(cfg.API.ProblemDetails)
	httpx.SetStrictJSONEnabled(cfg.API.StrictJSON)
	// S4/C-06：共享对象存储的参数在启动阶段 fail-fast 校验，缺配置绝不静默退化为本地磁盘。
	// 后台任务选主（pg-advisory）已在 internal/coordinator 落地，于后台任务装配处接入。
	if adapters.Storage == "object" {
		if err := cfg.ObjectStorage.ValidateObjectStorage(); err != nil {
			return nil, err
		}
	}
	logx.Infof("启动档位=%s 目标=%dC/%dMiB 功能集=%+v 适配器=%+v",
		def.Name, def.Target.CPUCores, def.Target.MemoryMiB, features, adapters)

	// 平台化：编译期模块注册与依赖校验。Features 仍控制路由裁剪；模块身份独立登记。
	moduleRegistry, enabledModules, err := builtin.Build(features)
	if err != nil {
		return nil, err
	}
	logx.Infof("已注册模块 %d 个，运行时启用 %d 个: %v（核心 %s %s）",
		len(moduleRegistry.List()), len(enabledModules), enabledModules,
		coreversion.Product, coreversion.Core)

	// 统一回滚：任何初始化失败按逆序释放已获得的资源，避免每处重复写关闭语句。
	var closers []func() error
	committed := false
	defer func() {
		if committed {
			return
		}
		for i := len(closers) - 1; i >= 0; i-- {
			_ = closers[i]()
		}
	}()

	var sqlDB *sql.DB
	var readDB *sql.DB
	var listDB *sql.DB
	var dbClose func() error
	if adapters.Database == "readwrite-split" {
		router, err := db.OpenRouter(context.Background(), cfg.Database)
		if err != nil {
			return nil, err
		}
		dbClose = router.Close
		sqlDB = router.Writer()
		readDB = router.Reader()
		if readDB == nil {
			return nil, errors.New("读写分离已启用但读副本路由未建立")
		}
		// 键集游标列表必须读主库：从库复制延迟会让「上一页末尾」在副本上位置漂移，
		// 造成跨页漏数或重复（写主读从 + 游标翻页的典型混合口径问题）。
		// Router.Reader() 保留给「允许复制延迟、非连续翻页」的派生查询，
		// 母版当前没有这类查询，因此不在默认装配里把任何列表交给从库。
		listDB = sqlDB
		logx.Info("已启用读写分离路由：游标列表与所有写路径走主库，读副本仅供允许延迟的派生查询")
	} else {
		pool, err := db.Open(context.Background(), cfg.Database)
		if err != nil {
			return nil, err
		}
		dbClose = pool.Close
		sqlDB = pool.DB()
		readDB = sqlDB
		listDB = sqlDB
	}
	closers = append(closers, dbClose)

	// V2.0：启动核对核心依赖迁移，避免半升级进程对外服务。
	versionReport, err := versioncheck.Check(context.Background(), sqlDB, nil)
	if err != nil {
		return nil, err
	}
	logx.Infof("版本核对通过：%s %s，已应用迁移 %d 条",
		versionReport.Product, versionReport.CoreVersion, versionReport.AppliedCount)

	if err := moduleRegistry.RunInitialize(context.Background(), enabledModules); err != nil {
		return nil, fmt.Errorf("模块初始化失败: %w", err)
	}

	var redisClient *cache.Client
	var cacheClose func() error
	if adapters.Cache != "none" {
		redisClient, err = cache.New(cfg.Redis)
		if err != nil {
			return nil, err
		}
		cacheClose = redisClient.Close
		closers = append(closers, cacheClose)
		pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if pingErr := redisClient.Ping(pingCtx); pingErr != nil {
			logx.Errorf("Redis 暂不可用，缓存按降级处理: %v", pingErr)
		}
		cancel()
	}

	issuer, err := auth.NewTokenIssuer(cfg.Auth.JWTSecret(), cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience, cfg.Auth.JWTTTL())
	if err != nil {
		return nil, err
	}
	userStore := user.NewPostgresStore(sqlDB)
	tenantStore := tenant.NewPostgresStore(sqlDB)
	telegramSvc, err := telegram.NewService(sqlDB, cfg.Auth.JWTSecret())
	if err != nil {
		return nil, err
	}
	recorder := telegram.WrapRecorder(audit.NewPostgresRecorder(sqlDB), telegramSvc)
	securityRecorder := audit.NewPostgresSecurityRecorder(sqlDB)
	loginHandler, err := api.NewLoginHandler(userStore, issuer, cfg.Auth.JWTTTL(), recorder)
	if err != nil {
		return nil, err
	}
	loginHandler.WithTenantResolver(tenantStore)
	// 用户列表是纯只读、无事务的查询，允许读副本的短暂复制延迟；其余用户读写仍走主库。
	userListHandler, err := api.NewUserListHandler(user.NewPostgresStore(listDB))
	if err != nil {
		return nil, err
	}
	enforcer, err := authz.NewWithAdapter(authz.NewSQLAdapter(sqlDB))
	if err != nil {
		return nil, err
	}
	authzHandler, err := api.NewAuthzHandler(enforcer, recorder)
	if err != nil {
		return nil, err
	}
	authzHandler.WithUsers(userStore)
	// 阶段 8：用户 / 角色 / 功能设置统一走主库；写操作在事务内改 casbin_rule 并写审计，
	// 提交后由 enforcer.Reload() 让当前实例的内存模型与数据库事实源对齐。
	adminStore := rbac.NewStore(sqlDB)
	enforcer.WithCodeResolver(adminStore)
	authzHandler.WithRoleCatalog(adminStore)
	adminHandler, err := api.NewAdminHandler(adminStore, enforcer)
	if err != nil {
		return nil, err
	}
	// 阶段 9：用户扩展（主体类型 / TOTP / 其它平台身份）与登录二步。
	// 主密钥只从环境变量解析，TOTP 共享密钥以 AES-256-GCM 密文入库，挑战票据用独立派生密钥签名。
	mfaCipher, err := userx.NewSecretCipher(cfg.Auth.JWTSecret())
	if err != nil {
		return nil, err
	}
	challengeTickets, err := userx.NewTicketManager(cfg.Auth.JWTSecret())
	if err != nil {
		return nil, err
	}
	extensionStore := userx.NewStore(sqlDB, mfaCipher)
	openAPIStore := apiregistry.NewStore(sqlDB)
	lifecycleStore := userlife.NewPostgresStore(sqlDB,
		userlife.WithAnonymizeOnClose(cfg.Auth.AnonymizeOnClose),
		userlife.WithAfterTransition(func(ctx context.Context, tenantID, userID, operation string, _ *userlife.Account) error {
			// 状态变更后清 MFA 挑战态，避免旧挑战票换取新令牌；WebSocket 等长连接可再挂钩子。
			if err := extensionStore.InvalidateLoginChallenges(ctx, tenantID, userID); err != nil {
				return err
			}
			if !userlife.IsRestrictiveOperation(operation) {
				return nil
			}
			_, err := openAPIStore.RevokeKeysForUser(ctx, tenantID, userID)
			return err
		}),
	)
	lifecycleHandler, err := api.NewLifecycleHandler(lifecycleStore, enforcer)
	if err != nil {
		return nil, err
	}
	loginLockHandler, err := api.NewLoginLockHandler(userStore, enforcer, recorder)
	if err != nil {
		return nil, err
	}
	createUserHandler, err := api.NewCreateUserHandler(adminStore, recorder)
	if err != nil {
		return nil, err
	}
	createUserHandler.WithPolicyReloader(enforcer)
	extensionHandler, err := api.NewExtensionHandler(extensionStore, cfg.Auth.JWTIssuer)
	if err != nil {
		return nil, err
	}
	challengeHandler, err := api.NewMFAChallengeHandler(extensionStore, challengeTickets,
		issuer, cfg.Auth.JWTTTL(), recorder)
	if err != nil {
		return nil, err
	}
	challengeHandler.WithUsers(userStore)
	loginHandler.WithMFA(extensionStore, challengeTickets)
	registrationStore := registration.NewPostgresStore(sqlDB)
	registrationHandler, err := api.NewRegistrationHandler(registrationStore, userStore, tenantStore, enforcer, recorder)
	if err != nil {
		return nil, err
	}

	// V2.0：系统设置（定时任务 / 开放 API 在依赖 Store 就绪后注册）。
	settingsHandler, err := api.NewSystemSettingsHandler(sysconfig.NewStore(sqlDB))
	if err != nil {
		return nil, err
	}

	// 限流器按适配器选择。登录/MFA 使用 Redis 时采用失败关闭，避免多实例 fallback 放大额度。
	// IP 限流挡单源爆破；身份限流挡跨 IP 同用户名撞码。
	var loginLimiter ratelimit.Allowance
	var loginIdentityLimiter ratelimit.Allowance
	if adapters.Limiter == "local" || redisClient == nil {
		loginLimiter, err = ratelimit.New(cfg.RateLimit.LoginPerSecond,
			cfg.RateLimit.LoginBurst, cfg.RateLimit.MaxKeys)
		if err != nil {
			return nil, err
		}
		loginIdentityLimiter, err = ratelimit.New(cfg.RateLimit.LoginIdentityPerSecond,
			cfg.RateLimit.LoginIdentityBurst, cfg.RateLimit.MaxKeys)
		if err != nil {
			return nil, err
		}
	} else {
		redisLimiter, err := ratelimit.NewRedis(redisClient, cfg.RateLimit.LoginPerSecond,
			cfg.RateLimit.LoginBurst, cfg.RateLimit.MaxKeys, ratelimit.LoginKeyPrefix)
		if err != nil {
			return nil, err
		}
		loginLimiter = redisLimiter.WithFailureMode(ratelimit.FailureClosed)
		identityRedis, err := ratelimit.NewRedis(redisClient, cfg.RateLimit.LoginIdentityPerSecond,
			cfg.RateLimit.LoginIdentityBurst, cfg.RateLimit.MaxKeys, ratelimit.LoginIdentityKeyPrefix)
		if err != nil {
			return nil, err
		}
		loginIdentityLimiter = identityRedis.WithFailureMode(ratelimit.FailureClosed)
	}
	loginHandler.WithIdentityLimiter(loginIdentityLimiter, securityRecorder)
	challengeHandler.WithIdentityLimiter(loginIdentityLimiter, securityRecorder)

	idempotencyStore := idempotency.NewPostgresStore(sqlDB)
	idempotencyMiddleware, err := idempotency.New(idempotencyStore, recorder)
	if err != nil {
		return nil, err
	}

	// 定时任务白名单：手动触发与后台 Worker 共用同一清理实现，禁止 Shell/动态代码。
	schedulerRegistry := scheduler.NewRegistry()
	if err := schedulerRegistry.Register("system.idempotency.cleanup", func(ctx context.Context, _ scheduler.Job) error {
		removed, err := idempotencyStore.DeleteExpired(ctx, time.Now(), idempotency.DefaultCleanupBatch)
		if err != nil {
			return err
		}
		if removed > 0 {
			logx.Infof("定时任务清理过期幂等记录 %d 条", removed)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := schedulerRegistry.Register("system.security.cleanup", func(ctx context.Context, _ scheduler.Job) error {
		removed, err := securityRecorder.DeleteBefore(ctx, time.Now().Add(-audit.DefaultSecurityRetention), 500)
		if err != nil {
			return err
		}
		if removed > 0 {
			logx.Infof("定时任务清理过期安全事件 %d 条", removed)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := schedulerRegistry.Register("system.userlife.unfreeze_expired", func(ctx context.Context, _ scheduler.Job) error {
		released, err := lifecycleStore.ReleaseExpiredFreezes(ctx, time.Now(), userlife.DefaultExpireBatch)
		if err != nil {
			return err
		}
		if released > 0 {
			logx.Infof("定时任务自动解冻到期冻结账户 %d 个", released)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	schedulerStore := scheduler.NewStore(sqlDB)
	schedulerHandler, err := api.NewSchedulerHandler(schedulerStore, schedulerRegistry)
	if err != nil {
		return nil, err
	}
	openHandlers := apiregistry.NewHandlerRegistry()
	if err := openHandlers.Register("system.echo", api.EchoOpenHandler); err != nil {
		return nil, err
	}
	if err := openHandlers.Register("system.ping", api.PingOpenHandler); err != nil {
		return nil, err
	}
	if err := openHandlers.Register("system.version", api.VersionOpenHandler); err != nil {
		return nil, err
	}
	openAPIHandler, err := api.NewOpenAPIHandler(openAPIStore, openHandlers)
	if err != nil {
		return nil, err
	}
	// 两种存储实现共享同一 FullStorage 接口：handler 与后台任务无需感知档位差异。
	// 本地实现启动时即创建根目录，磁盘不可用快速失败；共享实现不发起网络请求，
	// 连通性由启动探活与首次业务请求暴露，配置错误已在上面 fail-fast 校验。
	var fileStorage storage.FullStorage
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
		fileStorage = objStore
		logx.Infof("已启用共享对象存储 bucket=%s region=%s pathStyle=%v",
			objCfg.Bucket, objCfg.Region, objCfg.PathStyle)
	} else {
		localStore, err := storage.NewLocalStorage(cfg.FileStorage.NormalizedRootDir())
		if err != nil {
			return nil, err
		}
		fileStorage = localStore
	}
	fileMetaStore := filemeta.NewPostgresStore(sqlDB)
	filesHandler, err := api.NewFileHandler(fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.MaxUploadBytes)
	if err != nil {
		return nil, err
	}
	uploadStore := upload.NewPostgresStore(sqlDB)
	uploadHandler, err := api.NewUploadHandler(uploadStore, fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.ChunkSizeBytes, cfg.FileStorage.MaxUploadBytes,
		cfg.FileStorage.UploadSessionTTL())
	if err != nil {
		return nil, err
	}
	eventStore := event.NewPostgresStore(sqlDB)
	taskStore := task.NewPostgresStore(sqlDB).WithOutbox(event.AppendTx)
	tasksHandler, err := api.NewTaskHandler(taskStore, recorder)
	if err != nil {
		return nil, err
	}
	eventsHandler, err := api.NewEventHandler(eventStore, recorder)
	if err != nil {
		return nil, err
	}
	// 回调签名密钥可选；未配置时仅回调接口返回 503，其他接口照常运行。
	var webhookVerifier *webhook.Verifier
	if cfg.Webhook.Configured() {
		webhookVerifier, err = webhook.NewVerifier(cfg.Webhook.Secret(), cfg.Webhook.Tolerance(), cfg.Webhook.PreviousSecret())
		if err != nil {
			return nil, err
		}
	}
	webhookStore := webhook.NewPostgresStore(sqlDB)
	webhookHandler, err := api.NewWebhookHandler(webhookVerifier, webhookStore, recorder)
	if err != nil {
		return nil, err
	}
	notifyStore := notify.NewPostgresStore(sqlDB)

	consumers := make([]event.Consumer, 0, 1)
	if features.Notifications {
		consumers = append(consumers, notify.NewTaskNotificationConsumer(notifyStore))
	}
	// Outbox 投递 Worker：SKIP LOCKED + 租约保证多实例安全。
	eventWorker, err := event.NewWorker(eventStore, consumers,
		event.WithPollInterval(cfg.EventWorker.PollInterval()),
		event.WithBatchSize(cfg.EventWorker.BatchSize),
		event.WithLease(cfg.EventWorker.Lease()),
		event.WithMaxAttempts(cfg.EventWorker.MaxAttempts),
		event.WithBackoff(cfg.EventWorker.BackoffBase(), cfg.EventWorker.BackoffMax()),
	)
	if err != nil {
		return nil, err
	}

	notificationHandler, err := api.NewNotificationHandler(notifyStore, recorder)
	if err != nil {
		return nil, err
	}

	scheduleStore := resload.NewStore(sqlDB)
	scheduleEngine := resload.NewEngine(resload.Options{
		Interval:    time.Duration(cfg.ResourceSchedule.IntervalMs) * time.Millisecond,
		PoolMax:     cfg.Database.MaxOpenConns,
		MaxInFlight: cfg.App.MaxInFlight,
		MemoryMiB:   int64(cfg.ResourceSchedule.MemoryLimitMiB),
		Writer:      sqlDB,
		Reader:      readDB,
		Enabled:     !cfg.ResourceSchedule.Disabled,
	}, scheduleStore)
	scheduleHandler, err := api.NewResourceScheduleHandler(scheduleEngine)
	if err != nil {
		return nil, err
	}

	limitAPI := httpx.LimitConcurrency(cfg.App.MaxInFlight)
	checkers := []httpx.Checker{dbChecker{conn: sqlDB}}
	if redisClient != nil {
		checkers = append(checkers, redisChecker{client: redisClient})
	}

	// 中间件链按功能复用，避免每组路由重复拼装。
	authed := func(next http.HandlerFunc) http.HandlerFunc {
		return limitAPI(auth.RequireAuthWithSessionEvents(issuer, userStore, securityRecorder)(next))
	}
	permitted := func(path, method string, next http.HandlerFunc) http.HandlerFunc {
		return authed(authz.RequirePermission(enforcer, recorder, path, method)(next))
	}
	idempotent := func(fn http.HandlerFunc) http.HandlerFunc {
		return idempotencyMiddleware.Wrap(fn)
	}
	// 扩展模块路由门控：Features 控制是否注册；Gate 支持热更新启用集后拒绝已登记路径。
	moduleGate := module.NewGate(enabledModules, builtin.RouteBindings())
	platformModulesHandler := api.NewPlatformModulesHandler(features).WithGate(moduleGate)

	// 核心路由始终注册：健康、指标、认证、用户、RBAC。
	routes := []rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: httpx.Healthz},
		{Method: http.MethodGet, Path: "/readyz", Handler: httpx.Readyz(checkers...)},
		{Method: http.MethodGet, Path: "/metrics",
			Handler: httpx.PrivateNetworkOnly(promhttp.Handler().ServeHTTP)},
		{Method: http.MethodPost, Path: "/api/v1/auth/login",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(loginLimiter, ratelimit.ClientKey, securityRecorder)(loginHandler.Login))},
		{Method: http.MethodGet, Path: "/api/v1/auth/me",
			Handler: authed(api.MeWithPermissions(enforcer, cfg.FileStorage.MaxUploadBytes))},
		{Method: http.MethodGet, Path: "/api/v1/users",
			Handler: permitted("/api/v1/users", http.MethodGet, userListHandler.List)},
		{Method: http.MethodGet, Path: "/api/v1/users/login-locks",
			Handler: permitted("/api/v1/users/login-locks", http.MethodGet, loginLockHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/login-unlock",
			Handler: permitted("/api/v1/users/login-unlock", http.MethodPost, idempotent(loginLockHandler.Unlock))},
		{Method: http.MethodPost, Path: "/api/v1/users/login-ip-unlock",
			Handler: permitted("/api/v1/users/login-unlock", http.MethodPost, idempotent(loginLockHandler.UnlockIP))},
		{Method: http.MethodPost, Path: "/api/v1/users",
			Handler: permitted("/api/v1/users", http.MethodPost, idempotent(createUserHandler.Create))},
		{Method: http.MethodPost, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodPost, idempotent(authzHandler.GrantRole))},
		{Method: http.MethodGet, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodGet, authzHandler.ListRoles)},
		{Method: http.MethodDelete, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodDelete, idempotent(authzHandler.RevokeRole))},
		{Method: http.MethodPost, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodPost, idempotent(authzHandler.GrantPermission))},
		{Method: http.MethodGet, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodGet, authzHandler.ListPermissions)},
		{Method: http.MethodDelete, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodDelete, idempotent(authzHandler.RevokePermission))},
		// ---- 阶段 8：用户 / 角色 / 功能点 / 审计设置（全部由 permitted() 强制授权）----
		{Method: http.MethodGet, Path: "/api/v1/roles",
			Handler: permitted("/api/v1/roles", http.MethodGet, adminHandler.ListRoles)},
		{Method: http.MethodPost, Path: "/api/v1/roles",
			Handler: permitted("/api/v1/roles", http.MethodPost, idempotent(adminHandler.CreateRole))},
		{Method: http.MethodPut, Path: "/api/v1/roles/:name",
			Handler: permitted("/api/v1/roles", http.MethodPut, idempotent(adminHandler.UpdateRole))},
		{Method: http.MethodDelete, Path: "/api/v1/roles/:name",
			Handler: permitted("/api/v1/roles", http.MethodDelete, idempotent(adminHandler.DeleteRole))},
		{Method: http.MethodPut, Path: "/api/v1/roles/:name/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodPut, idempotent(adminHandler.SetRolePermissions))},
		{Method: http.MethodGet, Path: "/api/v1/permission-catalog",
			Handler: permitted("/api/v1/permission-catalog", http.MethodGet, adminHandler.ListPermissionCatalog)},
		{Method: http.MethodPut, Path: "/api/v1/permission-catalog/:id",
			Handler: permitted("/api/v1/permission-catalog", http.MethodPut, idempotent(adminHandler.UpdatePermissionPoint))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id",
			Handler: permitted("/api/v1/users", http.MethodGet, adminHandler.GetUser)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id",
			Handler: permitted("/api/v1/users", http.MethodPut, idempotent(adminHandler.UpdateUser))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/password",
			Handler: permitted("/api/v1/users", http.MethodPost, idempotent(adminHandler.ResetPassword))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodPut, idempotent(adminHandler.SetUserRoles))},
		{Method: http.MethodGet, Path: "/api/v1/audit-logs",
			Handler: permitted("/api/v1/audit-logs", http.MethodGet, adminHandler.ListAudit)},
		// ---- 用户生命周期：状态查询、流水与受控迁移 ----
		{Method: http.MethodGet, Path: "/api/v1/users/:id/lifecycle",
			Handler: permitted("/api/v1/user-lifecycle", http.MethodGet, lifecycleHandler.GetLifecycle)},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/lifecycle/logs",
			Handler: permitted("/api/v1/user-lifecycle", http.MethodGet, lifecycleHandler.ListLifecycleLogs)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/freeze",
			Handler: permitted("/api/v1/user-lifecycle/freeze", http.MethodPost, idempotent(lifecycleHandler.Freeze))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/unfreeze",
			Handler: permitted("/api/v1/user-lifecycle/unfreeze", http.MethodPost, idempotent(lifecycleHandler.Unfreeze))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/disable",
			Handler: permitted("/api/v1/user-lifecycle/disable", http.MethodPost, idempotent(lifecycleHandler.Disable))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/restore",
			Handler: permitted("/api/v1/user-lifecycle/restore", http.MethodPost, idempotent(lifecycleHandler.Restore))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/lock",
			Handler: permitted("/api/v1/user-lifecycle/lock", http.MethodPost, idempotent(lifecycleHandler.Lock))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/request",
			Handler: permitted("/api/v1/user-lifecycle/close", http.MethodPost, idempotent(lifecycleHandler.CloseRequest))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/cancel",
			Handler: permitted("/api/v1/user-lifecycle/close", http.MethodPost, idempotent(lifecycleHandler.CloseCancel))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/confirm",
			Handler: permitted("/api/v1/user-lifecycle/close-confirm", http.MethodPost, idempotent(lifecycleHandler.CloseConfirm))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/restore-closed",
			Handler: permitted("/api/v1/user-lifecycle/restore-closed", http.MethodPost, idempotent(lifecycleHandler.RestoreClosed))},
		// ---- 平台化：模块目录（只读；授权/版本管理后续 Sprint）----
		{Method: http.MethodGet, Path: "/api/v1/platform/modules",
			Handler: permitted("/api/v1/platform/modules", http.MethodGet, platformModulesHandler.List)},
		// ---- V2.0：系统设置 / 定时任务 / 开放 API ----
		{Method: http.MethodGet, Path: "/api/v1/system/resource-schedule",
			Handler: permitted("/api/v1/system/resource-schedule", http.MethodGet, scheduleHandler.Status)},
		{Method: http.MethodGet, Path: "/api/v1/system/resource-schedule/logs",
			Handler: permitted("/api/v1/system/resource-schedule", http.MethodGet, scheduleHandler.Logs)},
		{Method: http.MethodGet, Path: "/api/v1/telegram/settings",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, telegramSvc.GetSettingsHandler)},
		{Method: http.MethodPut, Path: "/api/v1/telegram/settings",
			Handler: permitted("/api/v1/telegram/settings", http.MethodPut, idempotent(telegramSvc.PutSettingsHandler))},
		{Method: http.MethodGet, Path: "/api/v1/telegram/rules",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, telegramSvc.GetRulesHandler)},
		{Method: http.MethodPut, Path: "/api/v1/telegram/rules",
			Handler: permitted("/api/v1/telegram/settings", http.MethodPut, idempotent(telegramSvc.PutRulesHandler))},
		{Method: http.MethodGet, Path: "/api/v1/telegram/logs",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, telegramSvc.GetLogsHandler)},
		{Method: http.MethodPost, Path: "/api/v1/telegram/test",
			Handler: permitted("/api/v1/telegram/test", http.MethodPost, idempotent(telegramSvc.TestHandler))},
		{Method: http.MethodGet, Path: "/api/v1/system/settings",
			Handler: permitted("/api/v1/system/settings", http.MethodGet, settingsHandler.List)},
		{Method: http.MethodPut, Path: "/api/v1/system/settings",
			Handler: permitted("/api/v1/system/settings", http.MethodPut, idempotent(settingsHandler.Upsert))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/handlers",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, schedulerHandler.ListHandlers)},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, schedulerHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/scheduler/jobs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPost, idempotent(schedulerHandler.Create))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, schedulerHandler.Get)},
		{Method: http.MethodPut, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPut, idempotent(schedulerHandler.Update))},
		{Method: http.MethodDelete, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodDelete, idempotent(schedulerHandler.Delete))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs/:job_key/runs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, schedulerHandler.ListRuns)},
		{Method: http.MethodPost, Path: "/api/v1/scheduler/jobs/:job_key/run",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPost, idempotent(schedulerHandler.Trigger))},
		{Method: http.MethodGet, Path: "/api/v1/open-api/endpoints",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodGet, openAPIHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/open-api/endpoints",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPost, idempotent(openAPIHandler.Create))},
		{Method: http.MethodPut, Path: "/api/v1/open-api/endpoints/:endpoint_key",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPut, idempotent(openAPIHandler.Update))},
		{Method: http.MethodDelete, Path: "/api/v1/open-api/endpoints/:endpoint_key",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodDelete, idempotent(openAPIHandler.Delete))},
		{Method: http.MethodPost, Path: "/api/v1/open-api/endpoints/:endpoint_key/keys",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPost, idempotent(openAPIHandler.IssueKey))},
		// 固定开放入口：认证由 API Key / HMAC 完成，不走 Bearer permitted。
		{Method: http.MethodPost, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(openAPIHandler.Invoke)},
		{Method: http.MethodGet, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(openAPIHandler.Invoke)},
		{Method: http.MethodPut, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(openAPIHandler.Invoke)},
		{Method: http.MethodDelete, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(openAPIHandler.Invoke)},
		// ---- 阶段 9：用户主体类型、谷歌验证码与其它平台授权登录信息 ----
		// 全部设置端点由 permitted() 强制授权；唯一公开的 challenge 端点只接受短期票据，
		// 密码正确后不提前签发访问令牌。
		{Method: http.MethodPost, Path: "/api/v1/auth/mfa/challenge",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(loginLimiter, ratelimit.ClientKey, securityRecorder)(challengeHandler.ServeHTTP))},
		{Method: http.MethodGet, Path: "/api/v1/user-extensions/catalog",
			Handler: permitted("/api/v1/user-extensions", http.MethodGet, extensionHandler.Catalog)},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/extensions",
			Handler: permitted("/api/v1/user-extensions", http.MethodGet, extensionHandler.GetExtensions)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/extensions",
			Handler: permitted("/api/v1/user-extensions", http.MethodPut, idempotent(extensionHandler.SetExtensions))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodGet, extensionHandler.GetMFA)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(extensionHandler.GenerateTOTP))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp/confirm",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(extensionHandler.ConfirmTOTP))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp/verify",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(extensionHandler.VerifyTOTP))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodPut, idempotent(extensionHandler.SetMFAEnabled))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodDelete, idempotent(extensionHandler.ResetMFA))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodGet, extensionHandler.GetSecurity)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodPut, idempotent(extensionHandler.PutSecurity))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodDelete, idempotent(extensionHandler.DeleteSecurity))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/external-identities",
			Handler: permitted("/api/v1/user-external-identities", http.MethodGet, extensionHandler.ListExternalIdentities)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/external-identities",
			Handler: permitted("/api/v1/user-external-identities", http.MethodPost, idempotent(extensionHandler.CreateExternalIdentity))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/external-identities/:identity_id",
			Handler: permitted("/api/v1/user-external-identities", http.MethodPut, idempotent(extensionHandler.UpdateExternalIdentity))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/external-identities/:identity_id",
			Handler: permitted("/api/v1/user-external-identities", http.MethodDelete, idempotent(extensionHandler.DeleteExternalIdentity))},
	}
	streamRoutes := make([]rest.Route, 0, 4)

	if features.Registration {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/auth/register",
				Handler: limitAPI(ratelimit.MiddlewareWithEvents(loginLimiter, ratelimit.ClientKey, securityRecorder)(registrationHandler.Register))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/registrations",
				Handler: permitted("/api/v1/registrations", http.MethodGet, registrationHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/registrations/:id/approve",
				Handler: permitted("/api/v1/registrations", http.MethodPost, idempotent(registrationHandler.Approve))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/registrations/:id/reject",
				Handler: permitted("/api/v1/registrations", http.MethodPost, idempotent(registrationHandler.Reject))},
		)
	}
	if features.Files {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files",
				Handler: permitted("/api/v1/files", http.MethodGet, filesHandler.List)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/by-hash/:sha256",
				Handler: permitted("/api/v1/files", http.MethodGet, filesHandler.LookupByHash)},
			rest.Route{Method: http.MethodDelete, Path: "/api/v1/files/:id",
				Handler: permitted("/api/v1/files", http.MethodDelete, idempotent(filesHandler.Delete))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/:id/restore",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(filesHandler.Restore))},
		)
		streamRoutes = append(streamRoutes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files",
				Handler: permitted("/api/v1/files", http.MethodPost, filesHandler.Upload)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/:id",
				Handler: permitted("/api/v1/files", http.MethodGet, filesHandler.Download)},
		)
	}
	if features.ChunkedUpload {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/uploads",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(uploadHandler.Create))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/files/uploads/:upload_id",
				Handler: permitted("/api/v1/files", http.MethodGet, uploadHandler.Get)},
			rest.Route{Method: http.MethodDelete, Path: "/api/v1/files/uploads/:upload_id",
				Handler: permitted("/api/v1/files", http.MethodDelete, idempotent(uploadHandler.Cancel))},
		)
		streamRoutes = append(streamRoutes,
			rest.Route{Method: http.MethodPut, Path: "/api/v1/files/uploads/:upload_id/parts/:index",
				Handler: permitted("/api/v1/files", http.MethodPut, uploadHandler.PutPart)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/files/uploads/:upload_id/complete",
				Handler: permitted("/api/v1/files", http.MethodPost, idempotent(uploadHandler.Complete))},
		)
	}
	if features.Tasks {
		routes = append(routes,
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(tasksHandler.Create))},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/tasks",
				Handler: permitted("/api/v1/tasks", http.MethodGet, tasksHandler.List)},
			rest.Route{Method: http.MethodGet, Path: "/api/v1/tasks/:id",
				Handler: permitted("/api/v1/tasks", http.MethodGet, tasksHandler.Get)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/receipts",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(tasksHandler.SubmitReceipt))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/accept",
				Handler: permitted("/api/v1/tasks/approve", http.MethodPost, idempotent(tasksHandler.Accept))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/reject",
				Handler: permitted("/api/v1/tasks/approve", http.MethodPost, idempotent(tasksHandler.Reject))},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/tasks/:id/cancel",
				Handler: permitted("/api/v1/tasks", http.MethodPost, idempotent(tasksHandler.Cancel))},
		)
	}
	if features.Webhooks {
		// 外部回调由签名校验替代 Bearer 认证，租户标识在路径中显式提供。
		routes = append(routes, rest.Route{Method: http.MethodPost, Path: "/api/v1/webhooks/:tenant_id/:provider",
			Handler: limitAPI(webhookHandler.Receive)})
	}
	if features.Events {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/events",
				Handler: permitted("/api/v1/events", http.MethodGet, eventsHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/events/:id/retry",
				Handler: permitted("/api/v1/events", http.MethodPost, idempotent(eventsHandler.Retry))},
		)
	}
	if features.Notifications {
		routes = append(routes,
			rest.Route{Method: http.MethodGet, Path: "/api/v1/notifications",
				Handler: permitted("/api/v1/notifications", http.MethodGet, notificationHandler.List)},
			rest.Route{Method: http.MethodPost, Path: "/api/v1/notifications/:id/read",
				Handler: permitted("/api/v1/notifications", http.MethodPost, idempotent(notificationHandler.MarkRead))},
		)
	}

	server := rest.MustNewServer(cfg.RestConf)
	server.Use(httpx.RequestID)
	// W3C Trace Context：复用合法上游 trace-id 并回写 traceparent，供跨服务排障关联。
	server.Use(httpx.TraceContextMiddleware)
	server.Use(httpx.SecurityHeaders)
	server.Use(moduleGate.RequirePath())
	server.Use(scheduleEngine.Middleware)

	// 当前无弃用端点，空表为纯透传；派生平台按契约传入 DeprecationTable 即生效。
	server.Use(httpx.DeprecationMiddleware(nil))
	// 语言协商须早于所有业务中间件：错误提示在鉴权、幂等、限流阶段就可能产生。
	// 未配置时 applyDefaults 给出 zh-CN + en / UTC，响应体与存量中文文案完全等价。
	i18nConf, err := cfg.EffectiveI18n()
	if err != nil {
		return nil, err
	}
	server.Use(httpx.LanguageMiddleware(httpx.LanguageOptions{
		Default:   i18nConf.DefaultLanguage,
		Supported: i18nConf.SupportedLanguages,
	}))
	server.AddRoutes(routes)
	// 流式上传/下载与分片合并禁用 go-zero TimeoutHandler：该中间件会把响应整段缓冲到内存，
	// 且全局 Timeout（默认 20s）会中断慢速大文件传输。Timeout=0 跳过该中间件，由 Nginx
	// proxy_read_timeout、MaxInFlight 与 HTTP IdleTimeout 约束挂死连接。
	if len(streamRoutes) > 0 {
		server.AddRoutes(streamRoutes, rest.WithTimeout(0))
	}
	logx.Infof("已注册普通路由 %d 条、流式路由 %d 条", len(routes), len(streamRoutes))

	cleanupCtx, stopCleanup := context.WithCancel(context.Background())
	// S4/C-07：多实例部署时只有持锁实例运行清理、对账与 Outbox Worker。
	// 未取得领导权不是错误：该实例照常提供 HTTP 服务，后台任务上下文立即处于取消态。
	if adapters.WorkerCoordinator == "pg-advisory" {
		elector, err := coordinator.New(sqlDB, coordinator.DefaultLockID)
		if err != nil {
			stopCleanup()
			return nil, err
		}
		leaderCtx, err := elector.LeaderContext(cleanupCtx, 0)
		switch {
		case errors.Is(err, coordinator.ErrNotLeader):
			logx.Info("未获得后台任务领导权：本实例只提供 HTTP 服务")
			// 取消父上下文即可让所有后台任务立即退出，无需额外创建已取消的上下文。
			stopCleanup()
		case err != nil:
			stopCleanup()
			return nil, fmt.Errorf("后台任务选主失败: %w", err)
		default:
			cleanupCtx = leaderCtx
		}
	}
	policySyncCtx, stopPolicySync := context.WithCancel(context.Background())
	var appCache closer
	if cacheClose != nil {
		appCache = resourceCloser(cacheClose)
	}
	application := &App{
		cfg:         cfg,
		server:      server,
		cache:       appCache,
		database:    resourceCloser(dbClose),
		modules:     moduleRegistry,
		enabledMods: append([]string(nil), enabledModules...),
		moduleGate:  moduleGate,
		stopCleanup: func() {
			stopCleanup()
			stopPolicySync()
		},
	}

	// 授权版本同步必须在每个实例运行，不受后台任务领导权影响。
	application.startBackground(policySyncCtx, func(ctx context.Context) {
		enforcer.StartSyncLoop(ctx, authz.DefaultSyncInterval)
	})
	application.startBackground(policySyncCtx, scheduleEngine.Run)
	application.startBackground(policySyncCtx, telegramSvc.Run)

	// 后台任务按功能集裁剪；L1 只保留幂等键与安全事件清理。
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		idempotency.RunCleanup(ctx, idempotencyStore, idempotency.DefaultCleanupInterval)
	})
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		audit.RunSecurityCleanup(ctx, securityRecorder, time.Hour, audit.DefaultSecurityRetention)
	})
	// 产品态 Scheduler：按 Cron 触发白名单 Handler（与上列内置清理可并存；清理本身幂等）。
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		node, _ := os.Hostname()
		scheduler.NewWorker(schedulerStore, schedulerRegistry, node, scheduler.DefaultPollInterval).Run(ctx)
	})
	if features.Files {
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.Run(ctx, fileMetaStore, fileStorage, recorder,
				cfg.FileStorage.PurgeInterval(), cfg.FileStorage.PurgeRetention(), filemeta.DefaultPurgeBatch)
		})
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.RunStagingCleanup(ctx, fileStorage,
				fileretention.DefaultStagingInterval, fileretention.DefaultStagingRetention)
		})
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.RunReconcile(ctx, fileMetaStore, fileStorage, fileStorage, recorder,
				fileretention.DefaultReconcileInterval, fileretention.DefaultOrphanGrace, filemeta.DefaultObjectKeyBatch)
		})
	}
	if features.ChunkedUpload {
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			upload.RunCleanup(ctx, uploadStore, fileStorage, recorder,
				cfg.FileStorage.UploadCleanupInterval(), upload.DefaultCleanupBatch)
		})
	}
	if features.Events {
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			event.RunCleanup(ctx, eventStore, event.DefaultCleanupInterval,
				event.DefaultRetention, event.DefaultPurgeBatch)
		})
		application.startBackground(cleanupCtx, eventWorker.Run)
	}
	if features.Webhooks {
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			webhook.RunCleanup(ctx, webhookStore, webhook.DefaultCleanupInterval,
				webhook.DefaultRetention, webhook.DefaultPurgeBatch)
		})
	}
	if features.Notifications {
		application.startBackground(cleanupCtx, func(ctx context.Context) {
			notifyStore.RunCleanup(ctx, notify.DefaultCleanupInterval,
				notify.DefaultRetention, notify.DefaultPurgeBatch)
		})
	}

	if err := moduleRegistry.RunStart(context.Background(), enabledModules); err != nil {
		return nil, fmt.Errorf("模块启动失败: %w", err)
	}

	committed = true
	return application, nil
}

// startBackground 登记并启动一个后台协程。
// run 必须在 ctx 取消后尽快返回：shutdown 先取消 ctx 再等待 background，
// 超时后只记录错误并继续释放资源，因此 run 不得持有不可中断的阻塞调用。
func (a *App) startBackground(ctx context.Context, run func(context.Context)) {
	a.background.Add(1)
	go func() {
		defer a.background.Done()
		run(ctx)
	}()
}

// Run 启动 HTTP 服务并阻塞，直到收到信号或上下文取消。
func (a *App) Run(ctx context.Context) error {
	// go-zero 对启动失败会直接 panic 退出（rest/server.go handleError），
	// 先探测监听地址，把最常见的端口占用转为可读错误返回。
	if err := probeListenAddr(a.cfg.Host, a.cfg.Port); err != nil {
		return err
	}
	// StartWithOpts 会阻塞，且启动失败时 go-zero 直接 panic，因此必须放在独立协程。
	// started 用于确认 *http.Server 已注入 a.httpSrv：否则 shutdown 会跳过 HTTP 优雅关闭。
	started := make(chan struct{})
	go func() {
		a.server.StartWithOpts(func(svr *http.Server) {
			svr.ReadHeaderTimeout = a.cfg.App.ReadHeaderTimeout()
			svr.IdleTimeout = a.cfg.App.IdleTimeout()
			svr.MaxHeaderBytes = a.cfg.App.MaxHeaderBytes
			a.httpSrv = svr
			close(started)
		})
	}()
	<-started
	logx.Infof("HTTP 服务启动中: %s:%d", a.cfg.Host, a.cfg.Port)

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signalCh)

	select {
	case <-ctx.Done():
		logx.Info("收到上下文取消，开始关闭")
	case sig := <-signalCh:
		logx.Infof("收到信号 %s，开始关闭", sig)
	}
	return a.shutdown()
}

// shutdown 按固定顺序释放资源：HTTP 在途请求、后台协程、缓存、数据库。
func (a *App) shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.App.ShutdownTimeout())
	defer cancel()

	var errs []error
	if a.httpSrv != nil {
		if err := a.httpSrv.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("停止 HTTP 服务失败: %w", err))
		}
	}
	if a.stopCleanup != nil {
		a.stopCleanup()
	}
	// Wait 可能长时间阻塞，放入独立协程由 ShutdownTimeout 统一截断，
	// 避免单个后台任务卡住导致缓存与数据库连接池永远无法释放。
	backgroundDone := make(chan struct{})
	go func() {
		a.background.Wait()
		close(backgroundDone)
	}()
	select {
	case <-backgroundDone:
	case <-ctx.Done():
		errs = append(errs, fmt.Errorf("等待后台任务退出: %w", ctx.Err()))
	}
	if a.modules != nil {
		if err := a.modules.RunStop(ctx, a.enabledMods); err != nil {
			errs = append(errs, fmt.Errorf("停止模块失败: %w", err))
		}
	}
	if a.cache != nil {
		if err := a.cache.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭缓存失败: %w", err))
		}
	}
	if a.database != nil {
		if err := a.database.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭数据库连接池失败: %w", err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	logx.Info("资源已按顺序关闭")
	return nil
}

// probeListenAddr 探测监听地址是否可用。探测与正式启动之间仍存在极小竞争窗口，
// 若其间地址被抢占，go-zero 仍会 panic，此处只消除最常见的端口占用误用。
func probeListenAddr(host string, port int) error {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听地址 %s 失败，端口可能被占用: %w", addr, err)
	}
	return listener.Close()
}

type dbChecker struct {
	conn *sql.DB
}

// Name 实现 httpx.Checker，返回就绪探针使用的依赖名。
func (dbChecker) Name() string { return "postgres" }

// Required 实现 httpx.Checker：数据库是必需依赖，故障时 readyz 必须判定为未就绪。
func (dbChecker) Required() bool { return true }

// Check 实现 httpx.Checker，用 PingContext 验证连接池可用。
func (c dbChecker) Check(ctx context.Context) error { return c.conn.PingContext(ctx) }

type redisChecker struct {
	client *cache.Client
}

// Name 实现 httpx.Checker，返回就绪探针使用的依赖名。
func (redisChecker) Name() string { return "redis" }

// Required 实现 httpx.Checker：Redis 仅承担缓存与共享限流，限流器自带进程内降级与熔断，
// 故障时允许降级，不阻断就绪判定；降级次数应由监控指标另行观察。
func (redisChecker) Required() bool { return false }

// Check 实现 httpx.Checker，用 Ping 验证缓存客户端连通性。
func (c redisChecker) Check(ctx context.Context) error { return c.client.Ping(ctx) }
