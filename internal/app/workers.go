package app

import (
	"context"
	"os"
	"time"

	"aggrelay/internal/audit"
	"aggrelay/internal/authz"
	"aggrelay/internal/config"
	"aggrelay/internal/event"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/fileretention"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/modules/telegram"
	"aggrelay/internal/notify"
	"aggrelay/internal/profile"
	"aggrelay/internal/resload"
	"aggrelay/internal/scheduler"
	"aggrelay/internal/storage"
	"aggrelay/internal/upload"
	"aggrelay/internal/webhook"
)

// workerDeps 汇总后台任务所需的状态存储与适配器。
type workerDeps struct {
	cfg               *config.Config
	features          profile.Features
	enforcer          *authz.Enforcer
	scheduleEngine    *resload.Engine
	telegramSvc       *telegram.Service
	idempotencyStore  *idempotency.PostgresStore
	securityRecorder  *audit.PostgresSecurityRecorder
	schedulerStore    *scheduler.Store
	schedulerRegistry *scheduler.Registry
	fileMetaStore     *filemeta.PostgresStore
	fileStorage       storage.FullStorage
	recorder          audit.Recorder
	uploadStore       *upload.PostgresStore
	eventStore        *event.PostgresStore
	eventWorker       *event.Worker
	webhookStore      *webhook.PostgresStore
	notifyStore       *notify.PostgresStore
}

// startWorkers 按「每实例必跑」与「仅持锁实例运行」两类上下文启动后台协程。
// policySyncCtx 不受领导权影响，保证策略同步与调度引擎在每个实例一致运行。
func (a *App) startWorkers(policySyncCtx, cleanupCtx context.Context, d workerDeps) {
	// 授权版本同步必须在每个实例运行，不受后台任务领导权影响。
	a.startBackground(policySyncCtx, func(ctx context.Context) {
		d.enforcer.StartSyncLoop(ctx, authz.DefaultSyncInterval)
	})
	a.startBackground(policySyncCtx, d.scheduleEngine.Run)
	a.startBackground(policySyncCtx, d.telegramSvc.Run)

	// 后台任务按功能集裁剪；L1 只保留幂等键与安全事件清理。
	a.startBackground(cleanupCtx, func(ctx context.Context) {
		idempotency.RunCleanup(ctx, d.idempotencyStore, idempotency.DefaultCleanupInterval)
	})
	a.startBackground(cleanupCtx, func(ctx context.Context) {
		audit.RunSecurityCleanup(ctx, d.securityRecorder, time.Hour, audit.DefaultSecurityRetention)
	})
	// 产品态 Scheduler：按 Cron 触发白名单 Handler（与上列内置清理可并存；清理本身幂等）。
	a.startBackground(cleanupCtx, func(ctx context.Context) {
		node, _ := os.Hostname()
		scheduler.NewWorker(d.schedulerStore, d.schedulerRegistry, node, scheduler.DefaultPollInterval).Run(ctx)
	})
	if d.features.Files {
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.Run(ctx, d.fileMetaStore, d.fileStorage, d.recorder,
				d.cfg.FileStorage.PurgeInterval(), d.cfg.FileStorage.PurgeRetention(), filemeta.DefaultPurgeBatch)
		})
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.RunStagingCleanup(ctx, d.fileStorage,
				fileretention.DefaultStagingInterval, fileretention.DefaultStagingRetention)
		})
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			fileretention.RunReconcile(ctx, d.fileMetaStore, d.fileStorage, d.fileStorage, d.recorder,
				fileretention.DefaultReconcileInterval, fileretention.DefaultOrphanGrace, filemeta.DefaultObjectKeyBatch)
		})
	}
	if d.features.ChunkedUpload {
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			upload.RunCleanup(ctx, d.uploadStore, d.fileStorage, d.recorder,
				d.cfg.FileStorage.UploadCleanupInterval(), upload.DefaultCleanupBatch)
		})
	}
	if d.features.Events {
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			event.RunCleanup(ctx, d.eventStore, event.DefaultCleanupInterval,
				event.DefaultRetention, event.DefaultPurgeBatch)
		})
		a.startBackground(cleanupCtx, d.eventWorker.Run)
	}
	if d.features.Webhooks {
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			webhook.RunCleanup(ctx, d.webhookStore, webhook.DefaultCleanupInterval,
				webhook.DefaultRetention, webhook.DefaultPurgeBatch)
		})
	}
	if d.features.Notifications {
		a.startBackground(cleanupCtx, func(ctx context.Context) {
			d.notifyStore.RunCleanup(ctx, notify.DefaultCleanupInterval,
				notify.DefaultRetention, notify.DefaultPurgeBatch)
		})
	}
}
