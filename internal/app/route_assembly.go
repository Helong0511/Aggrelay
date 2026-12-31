package app

import (
	"github.com/zeromicro/go-zero/rest"

	"aggrelay/internal/platform/module"
)

// assembleRoutes 汇总启动期各阶段产物并构造 HTTP 路由表，
// 使 finish() 专注服务器装配与生命周期提交。
func (s *startup) assembleRoutes() (routes, streamRoutes []rest.Route, moduleGate *module.Gate) {
	s.userDeletionHandler.WithDeletionHooks(s.fileStorage, s.enforcer)
	return buildRoutes(routeDeps{
		cfg:                   s.cfg,
		features:              s.features,
		enabledModules:        s.enabledModules,
		sqlDB:                 s.sqlDB,
		redisClient:           s.redisClient,
		issuer:                s.issuer,
		userStore:             s.userStore,
		enforcer:              s.enforcer,
		recorder:              s.recorder,
		securityRecorder:      s.securityRecorder,
		idempotencyMiddleware: s.idempotencyMiddleware,
		scheduleEngine:        s.scheduleEngine,
		loginLimiter:          s.loginLimiter,
		loginHandler:          s.loginHandler,
		userListHandler:       s.userListHandler,
		loginLockHandler:      s.loginLockHandler,
		createUserHandler:     s.createUserHandler,
		authzHandler:          s.authzHandler,
		adminHandler:          s.adminHandler,
		lifecycleHandler:      s.lifecycleHandler,
		userPresenceHandler:   s.userPresenceHandler,
		userDeletionHandler:   s.userDeletionHandler,
		settingsHandler:       s.settingsHandler,
		scheduleHandler:       s.scheduleHandler,
		telegramSvc:           s.telegramSvc,
		schedulerHandler:      s.schedulerHandler,
		openAPIHandler:        s.openAPIHandler,
		challengeHandler:      s.challengeHandler,
		extensionHandler:      s.extensionHandler,
		registrationHandler:   s.registrationHandler,
		filesHandler:          s.filesHandler,
		uploadHandler:         s.uploadHandler,
		tasksHandler:          s.tasksHandler,
		eventsHandler:         s.eventsHandler,
		webhookHandler:        s.webhookHandler,
		notificationHandler:   s.notificationHandler,
	})
}
