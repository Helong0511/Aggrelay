package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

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
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/modules/builtin"
	"aggrelay/internal/modules/telegram"
	"aggrelay/internal/notify"
	"aggrelay/internal/platform/module"
	"aggrelay/internal/platform/versioncheck"
	"aggrelay/internal/profile"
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

// startup 按资源生命周期承载启动装配的中间依赖。
// 每个 init* 阶段只读取已就绪的字段并写回本阶段产物，使 New 成为可审阅的顺序编排，
// 且任一阶段失败都由 New 的统一 defer 逆序回滚已登记的 closers。
type startup struct {
	cfg            *config.Config
	def            profile.Definition
	features       profile.Features
	adapters       config.AdapterConf
	moduleRegistry *module.Registry
	enabledModules []string
	closers        []func() error
	committed      bool

	sqlDB       *sql.DB
	readDB      *sql.DB
	listDB      *sql.DB
	dbClose     func() error
	redisClient *cache.Client

	issuer               *auth.TokenIssuer
	userStore            *user.PostgresStore
	tenantStore          *tenant.PostgresStore
	telegramSvc          *telegram.Service
	recorder             audit.Recorder
	securityRecorder     *audit.PostgresSecurityRecorder
	loginHandler         *api.LoginHandler
	userListHandler      *api.UserListHandler
	enforcer             *authz.Enforcer
	authzHandler         *api.AuthzHandler
	adminStore           *rbac.Store
	adminHandler         *api.AdminHandler
	mfaCipher            *userx.SecretCipher
	challengeTickets     *userx.TicketManager
	extensionStore       *userx.Store
	openAPIStore         *apiregistry.Store
	lifecycleStore       *userlife.PostgresStore
	lifecycleHandler     *api.LifecycleHandler
	loginLockHandler     *api.LoginLockHandler
	createUserHandler    *api.CreateUserHandler
	extensionHandler     *api.ExtensionHandler
	challengeHandler     *api.MFAChallengeHandler
	registrationStore    *registration.PostgresStore
	registrationHandler  *api.RegistrationHandler
	settingsHandler      *api.SystemSettingsHandler
	loginLimiter         ratelimit.Allowance
	loginIdentityLimiter ratelimit.Allowance

	idempotencyStore      *idempotency.PostgresStore
	idempotencyMiddleware *idempotency.Middleware
	schedulerRegistry     *scheduler.Registry
	schedulerStore        *scheduler.Store
	schedulerHandler      *api.SchedulerHandler
	openAPIHandler        *api.OpenAPIHandler

	fileStorage         storage.FullStorage
	fileMetaStore       *filemeta.PostgresStore
	filesHandler        *api.FileHandler
	uploadStore         *upload.PostgresStore
	uploadHandler       *api.UploadHandler
	eventStore          *event.PostgresStore
	taskStore           *task.PostgresStore
	tasksHandler        *api.TaskHandler
	eventsHandler       *api.EventHandler
	webhookVerifier     *webhook.Verifier
	webhookStore        *webhook.PostgresStore
	webhookHandler      *api.WebhookHandler
	notifyStore         *notify.PostgresStore
	eventWorker         *event.Worker
	notificationHandler *api.NotificationHandler

	scheduleStore   *resload.Store
	scheduleEngine  *resload.Engine
	scheduleHandler *api.ResourceScheduleHandler
}

func (s *startup) addCloser(fn func() error) {
	s.closers = append(s.closers, fn)
}

// rollbackOnFailure 逆序释放启动过程中已获取的资源；committed 后为空操作。
func (s *startup) rollbackOnFailure() {
	if s.committed {
		return
	}
	for i := len(s.closers) - 1; i >= 0; i-- {
		_ = s.closers[i]()
	}
}

func newStartup(cfg *config.Config) (*startup, error) {
	s := &startup{cfg: cfg}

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
	// 共享对象存储的参数在启动阶段 fail-fast 校验，缺配置绝不静默退化为本地磁盘。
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

	s.def, s.features, s.adapters = def, features, adapters
	s.moduleRegistry, s.enabledModules = moduleRegistry, enabledModules
	return s, nil
}

// initConnections 建立数据库连接、核对迁移、初始化模块与缓存。
func (s *startup) initConnections() error {
	cfg, adapters, moduleRegistry, enabledModules := s.cfg, s.adapters, s.moduleRegistry, s.enabledModules
	var sqlDB *sql.DB
	var readDB *sql.DB
	var listDB *sql.DB
	var dbClose func() error
	if adapters.Database == "readwrite-split" {
		router, err := db.OpenRouter(context.Background(), cfg.Database)
		if err != nil {
			return err
		}
		dbClose = router.Close
		sqlDB = router.Writer()
		readDB = router.Reader()
		if readDB == nil {
			return errors.New("读写分离已启用但读副本路由未建立")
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
			return err
		}
		dbClose = pool.Close
		sqlDB = pool.DB()
		readDB = sqlDB
		listDB = sqlDB
	}
	s.addCloser(dbClose)

	// 启动核对核心依赖迁移，避免半升级进程对外服务。
	versionReport, err := versioncheck.Check(context.Background(), sqlDB, nil)
	if err != nil {
		return err
	}
	logx.Infof("版本核对通过：%s %s，已应用迁移 %d 条",
		versionReport.Product, versionReport.CoreVersion, versionReport.AppliedCount)

	if err := moduleRegistry.RunInitialize(context.Background(), enabledModules); err != nil {
		return fmt.Errorf("模块初始化失败: %w", err)
	}

	redisClient, err := openCache(cfg, adapters, func(close func() error) {
		s.addCloser(close)
	})
	if err != nil {
		return err
	}
	s.sqlDB, s.readDB, s.listDB, s.dbClose = sqlDB, readDB, listDB, dbClose
	s.redisClient = redisClient
	return nil
}

// initIdentity 构造认证、用户、授权、管理员设置与 MFA 相关的处理器。
func (s *startup) initIdentity() error {
	cfg, adapters, sqlDB, listDB, redisClient := s.cfg, s.adapters, s.sqlDB, s.listDB, s.redisClient
	issuer, err := auth.NewTokenIssuer(cfg.Auth.JWTSecret(), cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience, cfg.Auth.JWTTTL())
	if err != nil {
		return err
	}
	userStore := user.NewPostgresStore(sqlDB)
	tenantStore := tenant.NewPostgresStore(sqlDB)
	telegramSvc, err := telegram.NewService(sqlDB, cfg.Auth.JWTSecret())
	if err != nil {
		return err
	}
	recorder := telegram.WrapRecorder(audit.NewPostgresRecorder(sqlDB), telegramSvc)
	securityRecorder := audit.NewPostgresSecurityRecorder(sqlDB)
	loginHandler, err := api.NewLoginHandler(userStore, issuer, cfg.Auth.JWTTTL(), recorder)
	if err != nil {
		return err
	}
	loginHandler.WithTenantResolver(tenantStore)
	// 用户列表是纯只读、无事务的查询，允许读副本的短暂复制延迟；其余用户读写仍走主库。
	userListHandler, err := api.NewUserListHandler(user.NewPostgresStore(listDB))
	if err != nil {
		return err
	}
	// 启动/进程生命周期上下文：Casbin Adapter 接口不携带 ctx，注入进程级 ctx
	// 使策略读写可随进程关闭取消，避免 context.Background() 造成的不可取消 I/O。
	enforcer, err := authz.NewWithAdapter(authz.NewSQLAdapter(context.Background(), sqlDB))
	if err != nil {
		return err
	}
	authzHandler, err := api.NewAuthzHandler(enforcer, recorder)
	if err != nil {
		return err
	}
	authzHandler.WithUsers(userStore)
	// 用户 / 角色 / 功能设置统一走主库；写操作在事务内改 casbin_rule 并写审计，
	// 提交后由 enforcer.Reload() 让当前实例的内存模型与数据库事实源对齐。
	adminStore := rbac.NewStore(sqlDB)
	enforcer.WithCodeResolver(adminStore)
	authzHandler.WithRoleCatalog(adminStore)
	adminHandler, err := api.NewAdminHandler(adminStore, enforcer)
	if err != nil {
		return err
	}
	// 用户扩展（主体类型 / TOTP / 其它平台身份）与登录二步。
	// 主密钥只从环境变量解析，TOTP 共享密钥以 AES-256-GCM 密文入库，挑战票据用独立派生密钥签名。
	mfaCipher, err := userx.NewSecretCipher(cfg.Auth.JWTSecret())
	if err != nil {
		return err
	}
	challengeTickets, err := userx.NewTicketManager(cfg.Auth.JWTSecret())
	if err != nil {
		return err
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
		return err
	}
	loginLockHandler, err := api.NewLoginLockHandler(userStore, enforcer, recorder)
	if err != nil {
		return err
	}
	createUserHandler, err := api.NewCreateUserHandler(adminStore, recorder)
	if err != nil {
		return err
	}
	createUserHandler.WithPolicyReloader(enforcer)
	extensionHandler, err := api.NewExtensionHandler(extensionStore, cfg.Auth.JWTIssuer)
	if err != nil {
		return err
	}
	challengeHandler, err := api.NewMFAChallengeHandler(extensionStore, challengeTickets,
		issuer, cfg.Auth.JWTTTL(), recorder)
	if err != nil {
		return err
	}
	challengeHandler.WithUsers(userStore)
	loginHandler.WithMFA(extensionStore, challengeTickets)
	registrationStore := registration.NewPostgresStore(sqlDB)
	registrationHandler, err := api.NewRegistrationHandler(registrationStore, userStore, tenantStore, enforcer, recorder)
	if err != nil {
		return err
	}

	// 系统设置（定时任务 / 开放 API 在依赖 Store 就绪后注册）。
	settingsHandler, err := api.NewSystemSettingsHandler(sysconfig.NewStore(sqlDB))
	if err != nil {
		return err
	}

	loginLimiter, loginIdentityLimiter, err := selectLoginLimiters(cfg, adapters, redisClient)
	if err != nil {
		return err
	}
	loginHandler.WithIdentityLimiter(loginIdentityLimiter, securityRecorder)
	challengeHandler.WithIdentityLimiter(loginIdentityLimiter, securityRecorder)
	s.issuer, s.userStore, s.tenantStore, s.telegramSvc = issuer, userStore, tenantStore, telegramSvc
	s.recorder, s.securityRecorder = recorder, securityRecorder
	s.loginHandler, s.userListHandler = loginHandler, userListHandler
	s.enforcer, s.authzHandler, s.adminStore, s.adminHandler = enforcer, authzHandler, adminStore, adminHandler
	s.mfaCipher, s.challengeTickets, s.extensionStore, s.openAPIStore = mfaCipher, challengeTickets, extensionStore, openAPIStore
	s.lifecycleStore, s.lifecycleHandler = lifecycleStore, lifecycleHandler
	s.loginLockHandler, s.createUserHandler, s.extensionHandler = loginLockHandler, createUserHandler, extensionHandler
	s.challengeHandler, s.registrationStore, s.registrationHandler = challengeHandler, registrationStore, registrationHandler
	s.settingsHandler = settingsHandler
	s.loginLimiter, s.loginIdentityLimiter = loginLimiter, loginIdentityLimiter
	return nil
}

// initInfrastructure 构造幂等、定时任务白名单与开放 API 处理器。
func (s *startup) initInfrastructure() error {
	sqlDB, openAPIStore, lifecycleStore, securityRecorder, recorder := s.sqlDB, s.openAPIStore, s.lifecycleStore, s.securityRecorder, s.recorder
	idempotencyStore := idempotency.NewPostgresStore(sqlDB)
	idempotencyMiddleware, err := idempotency.New(idempotencyStore, recorder)
	if err != nil {
		return err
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
		return err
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
		return err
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
		return err
	}
	schedulerStore := scheduler.NewStore(sqlDB)
	schedulerHandler, err := api.NewSchedulerHandler(schedulerStore, schedulerRegistry)
	if err != nil {
		return err
	}
	openHandlers := apiregistry.NewHandlerRegistry()
	if err := openHandlers.Register("system.echo", api.EchoOpenHandler); err != nil {
		return err
	}
	if err := openHandlers.Register("system.ping", api.PingOpenHandler); err != nil {
		return err
	}
	if err := openHandlers.Register("system.version", api.VersionOpenHandler); err != nil {
		return err
	}
	openAPIHandler, err := api.NewOpenAPIHandler(openAPIStore, openHandlers)
	if err != nil {
		return err
	}
	s.idempotencyStore, s.idempotencyMiddleware = idempotencyStore, idempotencyMiddleware
	s.schedulerRegistry, s.schedulerStore, s.schedulerHandler = schedulerRegistry, schedulerStore, schedulerHandler
	s.openAPIHandler = openAPIHandler
	return nil
}

// initBusiness 构造文件、任务、事件、回调与通知等业务处理器及 Outbox Worker。
func (s *startup) initBusiness() error {
	var err error
	cfg, adapters, features, sqlDB := s.cfg, s.adapters, s.features, s.sqlDB
	idempotencyStore, recorder := s.idempotencyStore, s.recorder
	var fileStorage storage.FullStorage
	fileStorage, err = newFileStorage(cfg, adapters)
	if err != nil {
		return err
	}
	fileMetaStore := filemeta.NewPostgresStore(sqlDB)
	filesHandler, err := api.NewFileHandler(fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.MaxUploadBytes)
	if err != nil {
		return err
	}
	uploadStore := upload.NewPostgresStore(sqlDB)
	uploadHandler, err := api.NewUploadHandler(uploadStore, fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.ChunkSizeBytes, cfg.FileStorage.MaxUploadBytes,
		cfg.FileStorage.UploadSessionTTL())
	if err != nil {
		return err
	}
	eventStore := event.NewPostgresStore(sqlDB)
	taskStore := task.NewPostgresStore(sqlDB).WithOutbox(event.AppendTx)
	tasksHandler, err := api.NewTaskHandler(taskStore, recorder)
	if err != nil {
		return err
	}
	eventsHandler, err := api.NewEventHandler(eventStore, recorder)
	if err != nil {
		return err
	}
	// 回调签名密钥可选；未配置时仅回调接口返回 503，其他接口照常运行。
	var webhookVerifier *webhook.Verifier
	if cfg.Webhook.Configured() {
		webhookVerifier, err = webhook.NewVerifier(cfg.Webhook.Secret(), cfg.Webhook.Tolerance(), cfg.Webhook.PreviousSecret())
		if err != nil {
			return err
		}
	}
	webhookStore := webhook.NewPostgresStore(sqlDB)
	webhookHandler, err := api.NewWebhookHandler(webhookVerifier, webhookStore, recorder)
	if err != nil {
		return err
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
		return err
	}

	notificationHandler, err := api.NewNotificationHandler(notifyStore, recorder)
	if err != nil {
		return err
	}
	s.fileStorage, s.fileMetaStore, s.filesHandler = fileStorage, fileMetaStore, filesHandler
	s.uploadStore, s.uploadHandler = uploadStore, uploadHandler
	s.eventStore, s.taskStore, s.tasksHandler, s.eventsHandler = eventStore, taskStore, tasksHandler, eventsHandler
	s.webhookVerifier, s.webhookStore, s.webhookHandler = webhookVerifier, webhookStore, webhookHandler
	s.notifyStore, s.eventWorker, s.notificationHandler = notifyStore, eventWorker, notificationHandler
	return nil
}

// initRuntime 构造资源调度引擎与状态处理器。
func (s *startup) initRuntime() error {
	cfg, sqlDB, readDB := s.cfg, s.sqlDB, s.readDB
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
		return err
	}
	s.scheduleStore, s.scheduleEngine, s.scheduleHandler = scheduleStore, scheduleEngine, scheduleHandler
	return nil
}

// finish 装配 HTTP Server、后台选主、App 与后台任务；成功后标记 committed。
func (s *startup) finish() (*App, error) {
	cfg, features, enabledModules, sqlDB, redisClient := s.cfg, s.features, s.enabledModules, s.sqlDB, s.redisClient
	issuer, userStore, enforcer, recorder, securityRecorder := s.issuer, s.userStore, s.enforcer, s.recorder, s.securityRecorder
	idempotencyMiddleware, scheduleEngine, loginLimiter := s.idempotencyMiddleware, s.scheduleEngine, s.loginLimiter
	loginHandler, userListHandler, loginLockHandler, createUserHandler := s.loginHandler, s.userListHandler, s.loginLockHandler, s.createUserHandler
	authzHandler, adminHandler, lifecycleHandler, settingsHandler := s.authzHandler, s.adminHandler, s.lifecycleHandler, s.settingsHandler
	telegramSvc, schedulerHandler, scheduleHandler, openAPIHandler, challengeHandler := s.telegramSvc, s.schedulerHandler, s.scheduleHandler, s.openAPIHandler, s.challengeHandler
	extensionHandler, registrationHandler, filesHandler, uploadHandler := s.extensionHandler, s.registrationHandler, s.filesHandler, s.uploadHandler
	tasksHandler, eventsHandler, webhookHandler, notificationHandler := s.tasksHandler, s.eventsHandler, s.webhookHandler, s.notificationHandler
	adapters, moduleRegistry, dbClose := s.adapters, s.moduleRegistry, s.dbClose
	idempotencyStore, schedulerStore, schedulerRegistry := s.idempotencyStore, s.schedulerStore, s.schedulerRegistry
	fileMetaStore, fileStorage, uploadStore := s.fileMetaStore, s.fileStorage, s.uploadStore
	eventStore, eventWorker, webhookStore, notifyStore := s.eventStore, s.eventWorker, s.webhookStore, s.notifyStore
	routes, streamRoutes, moduleGate := buildRoutes(routeDeps{
		cfg:                   cfg,
		features:              features,
		enabledModules:        enabledModules,
		sqlDB:                 sqlDB,
		redisClient:           redisClient,
		issuer:                issuer,
		userStore:             userStore,
		enforcer:              enforcer,
		recorder:              recorder,
		securityRecorder:      securityRecorder,
		idempotencyMiddleware: idempotencyMiddleware,
		scheduleEngine:        scheduleEngine,
		loginLimiter:          loginLimiter,
		loginHandler:          loginHandler,
		userListHandler:       userListHandler,
		loginLockHandler:      loginLockHandler,
		createUserHandler:     createUserHandler,
		authzHandler:          authzHandler,
		adminHandler:          adminHandler,
		lifecycleHandler:      lifecycleHandler,
		settingsHandler:       settingsHandler,
		scheduleHandler:       scheduleHandler,
		telegramSvc:           telegramSvc,
		schedulerHandler:      schedulerHandler,
		openAPIHandler:        openAPIHandler,
		challengeHandler:      challengeHandler,
		extensionHandler:      extensionHandler,
		registrationHandler:   registrationHandler,
		filesHandler:          filesHandler,
		uploadHandler:         uploadHandler,
		tasksHandler:          tasksHandler,
		eventsHandler:         eventsHandler,
		webhookHandler:        webhookHandler,
		notificationHandler:   notificationHandler,
	})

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
	// 多实例部署时只有持锁实例运行清理、对账与 Outbox Worker。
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
	if redisClient != nil {
		appCache = resourceCloser(redisClient.Close)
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

	application.startWorkers(policySyncCtx, cleanupCtx, workerDeps{
		cfg:               cfg,
		features:          features,
		enforcer:          enforcer,
		scheduleEngine:    scheduleEngine,
		telegramSvc:       telegramSvc,
		idempotencyStore:  idempotencyStore,
		securityRecorder:  securityRecorder,
		schedulerStore:    schedulerStore,
		schedulerRegistry: schedulerRegistry,
		fileMetaStore:     fileMetaStore,
		fileStorage:       fileStorage,
		recorder:          recorder,
		uploadStore:       uploadStore,
		eventStore:        eventStore,
		eventWorker:       eventWorker,
		webhookStore:      webhookStore,
		notifyStore:       notifyStore,
	})

	if err := moduleRegistry.RunStart(context.Background(), enabledModules); err != nil {
		return nil, fmt.Errorf("模块启动失败: %w", err)
	}

	s.committed = true
	return application, nil
}
