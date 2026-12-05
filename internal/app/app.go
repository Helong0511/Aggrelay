// Package app 组装配置、日志、连接池、HTTP 服务与关闭顺序。
package app

import (
	"context"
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
	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
	"aggrelay/internal/cache"
	"aggrelay/internal/config"
	"aggrelay/internal/db"
	"aggrelay/internal/event"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/fileretention"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/notify"
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/registration"
	"aggrelay/internal/storage"
	"aggrelay/internal/task"
	"aggrelay/internal/tenant"
	"aggrelay/internal/upload"
	"aggrelay/internal/user"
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

// App 持有进程内全部长生命周期资源。
type App struct {
	cfg         *config.Config
	server      *rest.Server
	httpSrv     stopper
	cache       closer
	database    closer
	stopCleanup context.CancelFunc
	background  sync.WaitGroup
}

// New 初始化连接池、缓存客户端与路由。数据库不可用时快速失败。
func New(cfg *config.Config) (*App, error) {
	pool, err := db.Open(context.Background(), cfg.Database)
	if err != nil {
		return nil, err
	}

	redisClient, err := cache.New(cfg.Redis)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := redisClient.Ping(pingCtx); err != nil {
		logx.Errorf("Redis 暂不可用，缓存按降级处理: %v", err)
	}

	issuer, err := auth.NewTokenIssuer(cfg.Auth.JWTSecret(), cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience, cfg.Auth.JWTTTL())
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	userStore := user.NewPostgresStore(pool.DB())
	tenantStore := tenant.NewPostgresStore(pool.DB())
	recorder := audit.NewPostgresRecorder(pool.DB())
	securityRecorder := audit.NewPostgresSecurityRecorder(pool.DB())
	loginHandler, err := api.NewLoginHandler(userStore, issuer, cfg.Auth.JWTTTL(), recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	loginHandler.WithTenantResolver(tenantStore)
	createUserHandler, err := api.NewCreateUserHandler(userStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	userListHandler, err := api.NewUserListHandler(userStore)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	enforcer, err := authz.NewWithAdapter(authz.NewSQLAdapter(pool.DB()))
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	authzHandler, err := api.NewAuthzHandler(enforcer, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	authzHandler.WithUsers(userStore)
	registrationStore := registration.NewPostgresStore(pool.DB())
	registrationHandler, err := api.NewRegistrationHandler(registrationStore, userStore, tenantStore, enforcer, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	loginLimiter, err := ratelimit.NewRedis(redisClient, cfg.RateLimit.LoginPerSecond,
		cfg.RateLimit.LoginBurst, cfg.RateLimit.MaxKeys, ratelimit.LoginKeyPrefix)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	idempotencyStore := idempotency.NewPostgresStore(pool.DB())
	idempotencyMiddleware, err := idempotency.New(idempotencyStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	// 本地对象存储无需显式关闭；启动时即创建根目录，磁盘不可用快速失败。
	fileStorage, err := storage.NewLocalStorage(cfg.FileStorage.NormalizedRootDir())
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	fileMetaStore := filemeta.NewPostgresStore(pool.DB())
	filesHandler, err := api.NewFileHandler(fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.MaxUploadBytes)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	uploadStore := upload.NewPostgresStore(pool.DB())
	uploadHandler, err := api.NewUploadHandler(uploadStore, fileStorage, fileMetaStore,
		idempotencyStore, recorder, cfg.FileStorage.ChunkSizeBytes, cfg.FileStorage.MaxUploadBytes,
		cfg.FileStorage.UploadSessionTTL())
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	eventStore := event.NewPostgresStore(pool.DB())
	taskStore := task.NewPostgresStore(pool.DB()).WithOutbox(event.AppendTx)
	tasksHandler, err := api.NewTaskHandler(taskStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	eventsHandler, err := api.NewEventHandler(eventStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	// 回调签名密钥可选；未配置时仅回调接口返回 503，其他接口照常运行。
	var webhookVerifier *webhook.Verifier
	if cfg.Webhook.Configured() {
		webhookVerifier, err = webhook.NewVerifier(cfg.Webhook.Secret(), cfg.Webhook.Tolerance())
		if err != nil {
			_ = redisClient.Close()
			_ = pool.Close()
			return nil, err
		}
	}
	webhookStore := webhook.NewPostgresStore(pool.DB())
	webhookHandler, err := api.NewWebhookHandler(webhookVerifier, webhookStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	notifyStore := notify.NewPostgresStore(pool.DB())
	notificationHandler, err := api.NewNotificationHandler(notifyStore, recorder)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}
	// Outbox 投递 Worker：把事件分发给消费者（当前为任务通知消费者），失败退避重试、超限死信。
	eventWorker, err := event.NewWorker(eventStore, []event.Consumer{
		notify.NewTaskNotificationConsumer(notifyStore),
	},
		event.WithPollInterval(cfg.EventWorker.PollInterval()),
		event.WithBatchSize(cfg.EventWorker.BatchSize),
		event.WithLease(cfg.EventWorker.Lease()),
		event.WithMaxAttempts(cfg.EventWorker.MaxAttempts),
		event.WithBackoff(cfg.EventWorker.BackoffBase(), cfg.EventWorker.BackoffMax()),
	)
	if err != nil {
		_ = redisClient.Close()
		_ = pool.Close()
		return nil, err
	}

	limitAPI := httpx.LimitConcurrency(cfg.App.MaxInFlight)
	server := rest.MustNewServer(cfg.RestConf)
	server.Use(httpx.RequestID)
	server.Use(httpx.SecurityHeaders)
	server.AddRoutes([]rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: httpx.Healthz},
		{Method: http.MethodGet, Path: "/readyz", Handler: httpx.Readyz(
			dbChecker{pool: pool},
			redisChecker{client: redisClient},
		)},
		{Method: http.MethodGet, Path: "/metrics", Handler: promhttp.Handler().ServeHTTP},
		{Method: http.MethodPost, Path: "/api/v1/auth/login",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(loginLimiter, ratelimit.ClientKey, securityRecorder)(loginHandler.Login))},
		{Method: http.MethodPost, Path: "/api/v1/auth/register",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(loginLimiter, ratelimit.ClientKey, securityRecorder)(registrationHandler.Register))},
		{Method: http.MethodGet, Path: "/api/v1/auth/me", Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(api.MeWithPermissions(enforcer)))},
		{Method: http.MethodGet, Path: "/api/v1/users",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/users", http.MethodGet)(userListHandler.List)))},
		{Method: http.MethodPost, Path: "/api/v1/users",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/users", http.MethodPost)(
					idempotencyMiddleware.Wrap(createUserHandler.Create))))},
		{Method: http.MethodGet, Path: "/api/v1/registrations",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/registrations", http.MethodGet)(
					registrationHandler.List)))},
		{Method: http.MethodPost, Path: "/api/v1/registrations/:id/approve",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/registrations", http.MethodPost)(
					idempotencyMiddleware.Wrap(registrationHandler.Approve))))},
		{Method: http.MethodPost, Path: "/api/v1/registrations/:id/reject",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/registrations", http.MethodPost)(
					idempotencyMiddleware.Wrap(registrationHandler.Reject))))},
		{Method: http.MethodPost, Path: "/api/v1/authz/roles",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/roles", http.MethodPost)(
					idempotencyMiddleware.Wrap(authzHandler.GrantRole))))},
		{Method: http.MethodGet, Path: "/api/v1/authz/roles",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/roles", http.MethodGet)(
					authzHandler.ListRoles)))},
		{Method: http.MethodDelete, Path: "/api/v1/authz/roles",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/roles", http.MethodDelete)(
					idempotencyMiddleware.Wrap(authzHandler.RevokeRole))))},
		{Method: http.MethodPost, Path: "/api/v1/authz/permissions",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/permissions", http.MethodPost)(
					idempotencyMiddleware.Wrap(authzHandler.GrantPermission))))},
		{Method: http.MethodGet, Path: "/api/v1/authz/permissions",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/permissions", http.MethodGet)(
					authzHandler.ListPermissions)))},
		{Method: http.MethodDelete, Path: "/api/v1/authz/permissions",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/authz/permissions", http.MethodDelete)(
					idempotencyMiddleware.Wrap(authzHandler.RevokePermission))))},
		{Method: http.MethodPost, Path: "/api/v1/files/uploads",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodPost)(
					idempotencyMiddleware.Wrap(uploadHandler.Create))))},
		{Method: http.MethodGet, Path: "/api/v1/files/uploads/:upload_id",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodGet)(uploadHandler.Get)))},
		{Method: http.MethodDelete, Path: "/api/v1/files/uploads/:upload_id",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodDelete)(
					idempotencyMiddleware.Wrap(uploadHandler.Cancel))))},
		{Method: http.MethodGet, Path: "/api/v1/files",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodGet)(filesHandler.List)))},
		{Method: http.MethodGet, Path: "/api/v1/files/by-hash/:sha256",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodGet)(filesHandler.LookupByHash)))},
		{Method: http.MethodDelete, Path: "/api/v1/files/:id",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodDelete)(
					idempotencyMiddleware.Wrap(filesHandler.Delete))))},
		{Method: http.MethodPost, Path: "/api/v1/files/:id/restore",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodPost)(
					idempotencyMiddleware.Wrap(filesHandler.Restore))))},
		{Method: http.MethodPost, Path: "/api/v1/tasks",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodPost)(
					idempotencyMiddleware.Wrap(tasksHandler.Create))))},
		{Method: http.MethodGet, Path: "/api/v1/tasks",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodGet)(tasksHandler.List)))},
		{Method: http.MethodGet, Path: "/api/v1/tasks/:id",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodGet)(tasksHandler.Get)))},
		{Method: http.MethodPost, Path: "/api/v1/tasks/:id/receipts",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodPost)(
					idempotencyMiddleware.Wrap(tasksHandler.SubmitReceipt))))},
		{Method: http.MethodPost, Path: "/api/v1/tasks/:id/accept",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodPost)(
					idempotencyMiddleware.Wrap(tasksHandler.Accept))))},
		{Method: http.MethodPost, Path: "/api/v1/tasks/:id/reject",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodPost)(
					idempotencyMiddleware.Wrap(tasksHandler.Reject))))},
		{Method: http.MethodPost, Path: "/api/v1/tasks/:id/cancel",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/tasks", http.MethodPost)(
					idempotencyMiddleware.Wrap(tasksHandler.Cancel))))},
		// 外部回调由签名校验替代 Bearer 认证，租户标识在路径中显式提供。
		{Method: http.MethodPost, Path: "/api/v1/webhooks/:tenant_id/:provider",
			Handler: limitAPI(webhookHandler.Receive)},
		{Method: http.MethodGet, Path: "/api/v1/events",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/events", http.MethodGet)(eventsHandler.List)))},
		{Method: http.MethodPost, Path: "/api/v1/events/:id/retry",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/events", http.MethodPost)(
					idempotencyMiddleware.Wrap(eventsHandler.Retry))))},
		{Method: http.MethodGet, Path: "/api/v1/notifications",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/notifications", http.MethodGet)(notificationHandler.List)))},
		{Method: http.MethodPost, Path: "/api/v1/notifications/:id/read",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/notifications", http.MethodPost)(
					idempotencyMiddleware.Wrap(notificationHandler.MarkRead))))},
	})
	// 流式上传/下载与分片合并禁用 go-zero TimeoutHandler：该中间件会把响应整段缓冲到内存，
	// 且全局 Timeout（默认 20s）会中断慢速大文件传输。Timeout=0 跳过该中间件，由 Nginx
	// proxy_read_timeout、MaxInFlight 与 HTTP IdleTimeout 约束挂死连接。
	server.AddRoutes([]rest.Route{
		{Method: http.MethodPost, Path: "/api/v1/files",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodPost)(filesHandler.Upload)))},
		{Method: http.MethodPut, Path: "/api/v1/files/uploads/:upload_id/parts/:index",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodPut)(uploadHandler.PutPart)))},
		{Method: http.MethodPost, Path: "/api/v1/files/uploads/:upload_id/complete",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodPost)(
					idempotencyMiddleware.Wrap(uploadHandler.Complete))))},
		{Method: http.MethodGet, Path: "/api/v1/files/:id",
			Handler: limitAPI(auth.RequireAuthWithEvents(issuer, securityRecorder)(
				authz.RequirePermission(enforcer, recorder, "/api/v1/files", http.MethodGet)(filesHandler.Download)))},
	}, rest.WithTimeout(0))

	cleanupCtx, stopCleanup := context.WithCancel(context.Background())
	application := &App{
		cfg:         cfg,
		server:      server,
		cache:       redisClient,
		database:    pool,
		stopCleanup: stopCleanup,
	}
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		idempotency.RunCleanup(ctx, idempotencyStore, idempotency.DefaultCleanupInterval)
	})
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		audit.RunSecurityCleanup(ctx, securityRecorder, time.Hour, audit.DefaultSecurityRetention)
	})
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
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		upload.RunCleanup(ctx, uploadStore, fileStorage, recorder,
			cfg.FileStorage.UploadCleanupInterval(), upload.DefaultCleanupBatch)
	})
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		event.RunCleanup(ctx, eventStore, event.DefaultCleanupInterval,
			event.DefaultRetention, event.DefaultPurgeBatch)
	})
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		webhook.RunCleanup(ctx, webhookStore, webhook.DefaultCleanupInterval,
			webhook.DefaultRetention, webhook.DefaultPurgeBatch)
	})
	application.startBackground(cleanupCtx, eventWorker.Run)
	application.startBackground(cleanupCtx, func(ctx context.Context) {
		notifyStore.RunCleanup(ctx, notify.DefaultCleanupInterval,
			notify.DefaultRetention, notify.DefaultPurgeBatch)
	})

	return application, nil
}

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
	pool *db.Pool
}

func (dbChecker) Name() string { return "postgres" }

func (dbChecker) Required() bool { return true }

func (c dbChecker) Check(ctx context.Context) error { return c.pool.PingContext(ctx) }

type redisChecker struct {
	client *cache.Client
}

func (redisChecker) Name() string { return "redis" }

// Redis 仅承担缓存，故障时允许降级，不阻断就绪判定。
func (redisChecker) Required() bool { return false }

func (c redisChecker) Check(ctx context.Context) error { return c.client.Ping(ctx) }
