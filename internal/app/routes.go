package app

import (
	"database/sql"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/zeromicro/go-zero/rest"

	"aggrelay/internal/api"
	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
	"aggrelay/internal/cache"
	"aggrelay/internal/config"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/modules/builtin"
	"aggrelay/internal/modules/telegram"
	"aggrelay/internal/platform/module"
	"aggrelay/internal/profile"
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/resload"
	"aggrelay/internal/user"
)

// routeDeps 汇总路由层所需的所有中间件、处理器与依赖。
// 由 New 单一装配后传入，避免在装配函数内展开数百行路由声明。
type routeDeps struct {
	cfg                    *config.Config
	features               profile.Features
	enabledModules         []string
	sqlDB                  *sql.DB
	redisClient            *cache.Client
	issuer                 *auth.TokenIssuer
	userStore              *user.PostgresStore
	enforcer               *authz.Enforcer
	recorder               audit.Recorder
	securityRecorder       *audit.PostgresSecurityRecorder
	idempotencyMiddleware  *idempotency.Middleware
	scheduleEngine         *resload.Engine
	loginLimiter           ratelimit.Allowance
	loginHandler           *api.LoginHandler
	userListHandler        *api.UserListHandler
	loginLockHandler       *api.LoginLockHandler
	createUserHandler      *api.CreateUserHandler
	authzHandler           *api.AuthzHandler
	adminHandler           *api.AdminHandler
	lifecycleHandler       *api.LifecycleHandler
	userPresenceHandler    *api.UserPresenceHandler
	userDeletionHandler    *api.UserDeletionHandler
	platformModulesHandler *api.PlatformModulesHandler
	settingsHandler        *api.SystemSettingsHandler
	scheduleHandler        *api.ResourceScheduleHandler
	telegramSvc            *telegram.Service
	schedulerHandler       *api.SchedulerHandler
	openAPIHandler         *api.OpenAPIHandler
	challengeHandler       *api.MFAChallengeHandler
	extensionHandler       *api.ExtensionHandler
	registrationHandler    *api.RegistrationHandler
	filesHandler           *api.FileHandler
	uploadHandler          *api.UploadHandler
	tasksHandler           *api.TaskHandler
	eventsHandler          *api.EventHandler
	webhookHandler         *api.WebhookHandler
	notificationHandler    *api.NotificationHandler
}

// routeMiddleware 汇总按功能复用的 HTTP 中间件链，避免每组路由重复拼装。
type routeMiddleware struct {
	limitAPI   func(http.HandlerFunc) http.HandlerFunc
	authed     func(http.HandlerFunc) http.HandlerFunc
	permitted  func(path, method string, next http.HandlerFunc) http.HandlerFunc
	idempotent func(http.HandlerFunc) http.HandlerFunc
}

func newRouteMiddleware(d routeDeps) routeMiddleware {
	limitAPI := httpx.LimitConcurrency(d.cfg.App.MaxInFlight)
	authed := func(next http.HandlerFunc) http.HandlerFunc {
		return limitAPI(auth.RequireAuthWithSessionEvents(d.issuer, d.userStore, d.securityRecorder)(next))
	}
	permitted := func(path, method string, next http.HandlerFunc) http.HandlerFunc {
		return authed(authz.RequirePermission(d.enforcer, d.recorder, path, method)(next))
	}
	idempotent := func(fn http.HandlerFunc) http.HandlerFunc {
		return d.idempotencyMiddleware.Wrap(fn)
	}
	return routeMiddleware{limitAPI: limitAPI, authed: authed, permitted: permitted, idempotent: idempotent}
}

// buildRoutes 返回普通路由、流式路由与模块门控。
// 流式路由由调用方以 rest.WithTimeout(0) 注册，避免缓冲整个请求/响应体。
func buildRoutes(d routeDeps) (routes, streamRoutes []rest.Route, moduleGate *module.Gate) {
	m := newRouteMiddleware(d)
	// 扩展模块路由门控：Features 控制是否注册；Gate 支持热更新启用集后拒绝已登记路径。
	moduleGate = module.NewGate(d.enabledModules, builtin.RouteBindings())
	platformModulesHandler := api.NewPlatformModulesHandler(d.features).WithGate(moduleGate)
	routes = append(coreRoutes(d, m), platformRoutes(d, m, platformModulesHandler)...)
	routes, streamRoutes = appendModuleRoutes(d, m, routes, nil)
	return routes, streamRoutes, moduleGate
}

// coreRoutes 注册始终启用的健康、认证、用户、授权、管理员设置与生命周期路由。
func coreRoutes(d routeDeps, m routeMiddleware) []rest.Route {
	limitAPI, authed, permitted, idempotent := m.limitAPI, m.authed, m.permitted, m.idempotent
	checkers := []httpx.Checker{dbChecker{conn: d.sqlDB}}
	if d.redisClient != nil {
		checkers = append(checkers, redisChecker{client: d.redisClient})
	}
	routes := []rest.Route{
		{Method: http.MethodGet, Path: "/healthz", Handler: httpx.Healthz},
		{Method: http.MethodGet, Path: "/readyz", Handler: httpx.Readyz(checkers...)},
		{Method: http.MethodGet, Path: "/metrics",
			Handler: httpx.PrivateNetworkOnly(promhttp.Handler().ServeHTTP)},
		{Method: http.MethodPost, Path: "/api/v1/auth/login",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(d.loginLimiter, ratelimit.ClientKey, d.securityRecorder)(d.loginHandler.Login))},
		{Method: http.MethodGet, Path: "/api/v1/auth/me",
			Handler: authed(api.MeWithPermissions(d.enforcer, d.cfg.FileStorage.MaxUploadBytes))},
		{Method: http.MethodGet, Path: "/api/v1/users",
			Handler: permitted("/api/v1/users", http.MethodGet, d.userListHandler.List)},
		{Method: http.MethodGet, Path: "/api/v1/users/login-locks",
			Handler: permitted("/api/v1/users/login-locks", http.MethodGet, d.loginLockHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/login-unlock",
			Handler: permitted("/api/v1/users/login-unlock", http.MethodPost, idempotent(d.loginLockHandler.Unlock))},
		{Method: http.MethodPost, Path: "/api/v1/users/login-ip-unlock",
			Handler: permitted("/api/v1/users/login-unlock", http.MethodPost, idempotent(d.loginLockHandler.UnlockIP))},
		{Method: http.MethodPost, Path: "/api/v1/users",
			Handler: permitted("/api/v1/users", http.MethodPost, idempotent(d.createUserHandler.Create))},
		{Method: http.MethodPost, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodPost, idempotent(d.authzHandler.GrantRole))},
		{Method: http.MethodGet, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodGet, d.authzHandler.ListRoles)},
		{Method: http.MethodDelete, Path: "/api/v1/authz/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodDelete, idempotent(d.authzHandler.RevokeRole))},
		{Method: http.MethodPost, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodPost, idempotent(d.authzHandler.GrantPermission))},
		{Method: http.MethodGet, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodGet, d.authzHandler.ListPermissions)},
		{Method: http.MethodDelete, Path: "/api/v1/authz/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodDelete, idempotent(d.authzHandler.RevokePermission))},
		// ---- 用户 / 角色 / 功能点 / 审计设置（全部由 permitted() 强制授权）----
		{Method: http.MethodGet, Path: "/api/v1/roles",
			Handler: permitted("/api/v1/roles", http.MethodGet, d.adminHandler.ListRoles)},
		{Method: http.MethodPost, Path: "/api/v1/roles",
			Handler: permitted("/api/v1/roles", http.MethodPost, idempotent(d.adminHandler.CreateRole))},
		{Method: http.MethodPut, Path: "/api/v1/roles/:name",
			Handler: permitted("/api/v1/roles", http.MethodPut, idempotent(d.adminHandler.UpdateRole))},
		{Method: http.MethodDelete, Path: "/api/v1/roles/:name",
			Handler: permitted("/api/v1/roles", http.MethodDelete, idempotent(d.adminHandler.DeleteRole))},
		{Method: http.MethodPut, Path: "/api/v1/roles/:name/permissions",
			Handler: permitted("/api/v1/authz/permissions", http.MethodPut, idempotent(d.adminHandler.SetRolePermissions))},
		{Method: http.MethodGet, Path: "/api/v1/permission-catalog",
			Handler: permitted("/api/v1/permission-catalog", http.MethodGet, d.adminHandler.ListPermissionCatalog)},
		{Method: http.MethodPut, Path: "/api/v1/permission-catalog/:id",
			Handler: permitted("/api/v1/permission-catalog", http.MethodPut, idempotent(d.adminHandler.UpdatePermissionPoint))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id",
			Handler: permitted("/api/v1/users", http.MethodGet, d.adminHandler.GetUser)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id",
			Handler: permitted("/api/v1/users", http.MethodPut, idempotent(d.adminHandler.UpdateUser))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/password",
			Handler: permitted("/api/v1/users", http.MethodPost, idempotent(d.adminHandler.ResetPassword))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/roles",
			Handler: permitted("/api/v1/authz/roles", http.MethodPut, idempotent(d.adminHandler.SetUserRoles))},
		{Method: http.MethodGet, Path: "/api/v1/audit-logs",
			Handler: permitted("/api/v1/audit-logs", http.MethodGet, d.adminHandler.ListAudit)},
		// ---- 用户生命周期：状态查询、流水与受控迁移 ----
		{Method: http.MethodGet, Path: "/api/v1/users/:id/lifecycle",
			Handler: permitted("/api/v1/user-lifecycle", http.MethodGet, d.lifecycleHandler.GetLifecycle)},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/lifecycle/logs",
			Handler: permitted("/api/v1/user-lifecycle", http.MethodGet, d.lifecycleHandler.ListLifecycleLogs)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/freeze",
			Handler: permitted("/api/v1/user-lifecycle/freeze", http.MethodPost, idempotent(d.lifecycleHandler.Freeze))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/unfreeze",
			Handler: permitted("/api/v1/user-lifecycle/unfreeze", http.MethodPost, idempotent(d.lifecycleHandler.Unfreeze))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/disable",
			Handler: permitted("/api/v1/user-lifecycle/disable", http.MethodPost, idempotent(d.lifecycleHandler.Disable))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/restore",
			Handler: permitted("/api/v1/user-lifecycle/restore", http.MethodPost, idempotent(d.lifecycleHandler.Restore))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/lock",
			Handler: permitted("/api/v1/user-lifecycle/lock", http.MethodPost, idempotent(d.lifecycleHandler.Lock))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/request",
			Handler: permitted("/api/v1/user-lifecycle/close", http.MethodPost, idempotent(d.lifecycleHandler.CloseRequest))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/cancel",
			Handler: permitted("/api/v1/user-lifecycle/close", http.MethodPost, idempotent(d.lifecycleHandler.CloseCancel))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/close/confirm",
			Handler: permitted("/api/v1/user-lifecycle/close-confirm", http.MethodPost, idempotent(d.lifecycleHandler.CloseConfirm))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/lifecycle/restore-closed",
			Handler: permitted("/api/v1/user-lifecycle/restore-closed", http.MethodPost, idempotent(d.lifecycleHandler.RestoreClosed))},
		// ---- 在线会话、强制下线与彻底删除（仅超级管理员）----
		{Method: http.MethodGet, Path: "/api/v1/users/:id/sessions",
			Handler: permitted("/api/v1/users/sessions", http.MethodGet, d.userPresenceHandler.ListSessions)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/force-logout",
			Handler: permitted("/api/v1/users/force-logout", http.MethodPost, idempotent(d.userPresenceHandler.ForceLogout))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/delete-preview",
			Handler: permitted("/api/v1/users/delete-preview", http.MethodGet, d.userDeletionHandler.Preview)},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id",
			Handler: permitted("/api/v1/users/delete", http.MethodDelete, idempotent(d.userDeletionHandler.Delete))},
	}
	return routes
}

// platformRoutes 注册平台化目录、系统设置、调度、开放 API 与用户扩展路由。
func platformRoutes(d routeDeps, m routeMiddleware, platformModulesHandler *api.PlatformModulesHandler) []rest.Route {
	limitAPI, permitted, idempotent := m.limitAPI, m.permitted, m.idempotent
	return []rest.Route{
		// ---- 平台化：模块目录（只读；授权/版本管理后续 Sprint）----
		{Method: http.MethodGet, Path: "/api/v1/platform/modules",
			Handler: permitted("/api/v1/platform/modules", http.MethodGet, platformModulesHandler.List)},
		// ---- 系统设置 / 定时任务 / 开放 API ----
		{Method: http.MethodGet, Path: "/api/v1/system/resource-schedule",
			Handler: permitted("/api/v1/system/resource-schedule", http.MethodGet, d.scheduleHandler.Status)},
		{Method: http.MethodGet, Path: "/api/v1/system/resource-schedule/logs",
			Handler: permitted("/api/v1/system/resource-schedule", http.MethodGet, d.scheduleHandler.Logs)},
		{Method: http.MethodGet, Path: "/api/v1/telegram/settings",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, d.telegramSvc.GetSettingsHandler)},
		{Method: http.MethodPut, Path: "/api/v1/telegram/settings",
			Handler: permitted("/api/v1/telegram/settings", http.MethodPut, idempotent(d.telegramSvc.PutSettingsHandler))},
		{Method: http.MethodGet, Path: "/api/v1/telegram/rules",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, d.telegramSvc.GetRulesHandler)},
		{Method: http.MethodPut, Path: "/api/v1/telegram/rules",
			Handler: permitted("/api/v1/telegram/settings", http.MethodPut, idempotent(d.telegramSvc.PutRulesHandler))},
		{Method: http.MethodGet, Path: "/api/v1/telegram/logs",
			Handler: permitted("/api/v1/telegram/settings", http.MethodGet, d.telegramSvc.GetLogsHandler)},
		{Method: http.MethodPost, Path: "/api/v1/telegram/test",
			Handler: permitted("/api/v1/telegram/test", http.MethodPost, idempotent(d.telegramSvc.TestHandler))},
		{Method: http.MethodGet, Path: "/api/v1/system/settings",
			Handler: permitted("/api/v1/system/settings", http.MethodGet, d.settingsHandler.List)},
		{Method: http.MethodPut, Path: "/api/v1/system/settings",
			Handler: permitted("/api/v1/system/settings", http.MethodPut, idempotent(d.settingsHandler.Upsert))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/handlers",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, d.schedulerHandler.ListHandlers)},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, d.schedulerHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/scheduler/jobs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPost, idempotent(d.schedulerHandler.Create))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, d.schedulerHandler.Get)},
		{Method: http.MethodPut, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPut, idempotent(d.schedulerHandler.Update))},
		{Method: http.MethodDelete, Path: "/api/v1/scheduler/jobs/:job_key",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodDelete, idempotent(d.schedulerHandler.Delete))},
		{Method: http.MethodGet, Path: "/api/v1/scheduler/jobs/:job_key/runs",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodGet, d.schedulerHandler.ListRuns)},
		{Method: http.MethodPost, Path: "/api/v1/scheduler/jobs/:job_key/run",
			Handler: permitted("/api/v1/scheduler/jobs", http.MethodPost, idempotent(d.schedulerHandler.Trigger))},
		{Method: http.MethodGet, Path: "/api/v1/open-api/endpoints",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodGet, d.openAPIHandler.List)},
		{Method: http.MethodPost, Path: "/api/v1/open-api/endpoints",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPost, idempotent(d.openAPIHandler.Create))},
		{Method: http.MethodPut, Path: "/api/v1/open-api/endpoints/:endpoint_key",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPut, idempotent(d.openAPIHandler.Update))},
		{Method: http.MethodDelete, Path: "/api/v1/open-api/endpoints/:endpoint_key",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodDelete, idempotent(d.openAPIHandler.Delete))},
		{Method: http.MethodPost, Path: "/api/v1/open-api/endpoints/:endpoint_key/keys",
			Handler: permitted("/api/v1/open-api/endpoints", http.MethodPost, idempotent(d.openAPIHandler.IssueKey))},
		// 固定开放入口：认证由 API Key / HMAC 完成，不走 Bearer permitted。
		{Method: http.MethodPost, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(d.openAPIHandler.Invoke)},
		{Method: http.MethodGet, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(d.openAPIHandler.Invoke)},
		{Method: http.MethodPut, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(d.openAPIHandler.Invoke)},
		{Method: http.MethodDelete, Path: "/api/v1/open/:tenant_id/:endpoint_key",
			Handler: limitAPI(d.openAPIHandler.Invoke)},
		// ---- 用户主体类型、谷歌验证码与其它平台授权登录信息 ----
		// 全部设置端点由 permitted() 强制授权；唯一公开的 challenge 端点只接受短期票据，
		// 密码正确后不提前签发访问令牌。
		{Method: http.MethodPost, Path: "/api/v1/auth/mfa/challenge",
			Handler: limitAPI(ratelimit.MiddlewareWithEvents(d.loginLimiter, ratelimit.ClientKey, d.securityRecorder)(d.challengeHandler.ServeHTTP))},
		{Method: http.MethodGet, Path: "/api/v1/user-extensions/catalog",
			Handler: permitted("/api/v1/user-extensions", http.MethodGet, d.extensionHandler.Catalog)},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/extensions",
			Handler: permitted("/api/v1/user-extensions", http.MethodGet, d.extensionHandler.GetExtensions)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/extensions",
			Handler: permitted("/api/v1/user-extensions", http.MethodPut, idempotent(d.extensionHandler.SetExtensions))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodGet, d.extensionHandler.GetMFA)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(d.extensionHandler.GenerateTOTP))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp/confirm",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(d.extensionHandler.ConfirmTOTP))},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/mfa/totp/verify",
			Handler: permitted("/api/v1/user-mfa", http.MethodPost, idempotent(d.extensionHandler.VerifyTOTP))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodPut, idempotent(d.extensionHandler.SetMFAEnabled))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/mfa",
			Handler: permitted("/api/v1/user-mfa", http.MethodDelete, idempotent(d.extensionHandler.ResetMFA))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodGet, d.extensionHandler.GetSecurity)},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodPut, idempotent(d.extensionHandler.PutSecurity))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/security",
			Handler: permitted("/api/v1/user-security", http.MethodDelete, idempotent(d.extensionHandler.DeleteSecurity))},
		{Method: http.MethodGet, Path: "/api/v1/users/:id/external-identities",
			Handler: permitted("/api/v1/user-external-identities", http.MethodGet, d.extensionHandler.ListExternalIdentities)},
		{Method: http.MethodPost, Path: "/api/v1/users/:id/external-identities",
			Handler: permitted("/api/v1/user-external-identities", http.MethodPost, idempotent(d.extensionHandler.CreateExternalIdentity))},
		{Method: http.MethodPut, Path: "/api/v1/users/:id/external-identities/:identity_id",
			Handler: permitted("/api/v1/user-external-identities", http.MethodPut, idempotent(d.extensionHandler.UpdateExternalIdentity))},
		{Method: http.MethodDelete, Path: "/api/v1/users/:id/external-identities/:identity_id",
			Handler: permitted("/api/v1/user-external-identities", http.MethodDelete, idempotent(d.extensionHandler.DeleteExternalIdentity))},
	}
}
