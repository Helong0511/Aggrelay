// Package fileretention 定期物理清理超过保留期的逻辑删除文件。
// 先删除磁盘对象再物理删除元数据：对象删除失败时保留元数据，下一轮重试，
// 避免元数据先消失导致对象成为无法追踪的孤儿文件。
package fileretention

import (
	"context"
	"errors"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/httpx"
	"aggrelay/internal/storage"
)

const (
	// DefaultRetention 是逻辑删除后保留元数据与对象的默认时长。
	DefaultRetention = 7 * 24 * time.Hour
	// DefaultInterval 是后台清理任务的默认运行间隔。
	DefaultInterval = time.Hour
	// DefaultStagingRetention 是 staging 残留对象的保留时长。
	DefaultStagingRetention = time.Hour
	// DefaultStagingInterval 是 staging 残留清理任务的默认运行间隔。
	DefaultStagingInterval = time.Hour
	// MaxBatchesPerRun 约束单轮运行最多处理的批数，避免长时间占用数据库连接。
	MaxBatchesPerRun = 10
)

// Store 抽象待清理文件的查询与带锁物理清理。
type Store interface {
	ListPurgeCandidates(ctx context.Context, cutoff time.Time, limit int) ([]*filemeta.PurgedFile, error)
	PurgeOne(ctx context.Context, tenantID, id string,
		deleteObject func(ctx context.Context, objectKey string) error) error
}

// ObjectDeleter 抽象磁盘对象删除。
type ObjectDeleter interface {
	DeleteObject(ctx context.Context, key string) error
}

// StagingPruner 抽象 staging 残留对象清理。
type StagingPruner interface {
	PruneStaging(ctx context.Context, olderThan time.Time) (int, error)
}

// RunStagingCleanup 周期性清理 staging 目录中超过保留期的残留对象，直到上下文取消。
// 启动时先执行一轮；进程崩溃遗留的临时对象由此兜底。
func RunStagingCleanup(ctx context.Context, pruner StagingPruner, interval, retention time.Duration) {
	if pruner == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultStagingInterval
	}
	if retention <= 0 {
		retention = DefaultStagingRetention
	}

	run := func() {
		removed, err := pruner.PruneStaging(ctx, time.Now().Add(-retention))
		if err != nil && ctx.Err() == nil {
			logx.Errorf("清理 staging 残留对象失败: %v", err)
		}
		if removed > 0 {
			logx.Infof("清理 staging 残留对象 %d 个", removed)
		}
	}
	run()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			run()
		}
	}
}

// Run 周期性执行物理清理，直到上下文取消。启动时先执行一轮。
// interval、retention 非正数或 batch 越界时回落到默认值。
func Run(ctx context.Context, store Store, objects ObjectDeleter, recorder audit.Recorder,
	interval, retention time.Duration, batch int) {
	if store == nil || objects == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultInterval
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	if batch < 1 || batch > filemeta.MaxPurgeBatch {
		batch = filemeta.DefaultPurgeBatch
	}

	run := func() {
		cutoff := time.Now().Add(-retention)
		if removed := PurgeOnce(ctx, store, objects, recorder, cutoff, batch); removed > 0 {
			logx.Infof("物理清理过期文件 %d 个", removed)
		}
	}
	run()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			run()
		}
	}
}

// PurgeOnce 执行一轮清理，最多处理 MaxBatchesPerRun 批，返回物理删除成功的文件数。
// 单个文件的对象删除或元数据删除失败只记运行日志并跳过，留待下一轮重试。
func PurgeOnce(ctx context.Context, store Store, objects ObjectDeleter, recorder audit.Recorder,
	cutoff time.Time, batch int) int {
	if store == nil || objects == nil {
		return 0
	}
	if batch < 1 || batch > filemeta.MaxPurgeBatch {
		batch = filemeta.DefaultPurgeBatch
	}

	removed := 0
	for i := 0; i < MaxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			return removed
		}
		candidates, err := store.ListPurgeCandidates(ctx, cutoff, batch)
		if err != nil {
			logx.Errorf("查询待清理文件失败: %v", err)
			return removed
		}
		if len(candidates) == 0 {
			return removed
		}
		for _, f := range candidates {
			err := store.PurgeOne(ctx, f.TenantID, f.ID, func(ctx context.Context, objectKey string) error {
				if err := objects.DeleteObject(ctx, objectKey); err != nil &&
					!errors.Is(err, storage.ErrNotFound) {
					return err
				}
				return nil
			})
			if err != nil {
				if !errors.Is(err, filemeta.ErrNotFound) {
					logx.Errorf("物理清理文件 %s 失败: %v", f.ID, err)
				}
				continue
			}
			removed++
			recordPurge(ctx, recorder, f)
		}
		if len(candidates) < batch {
			return removed
		}
	}
	return removed
}

// recordPurge 记录物理清理审计；失败只记运行日志，不影响清理流程。
func recordPurge(ctx context.Context, recorder audit.Recorder, f *filemeta.PurgedFile) {
	if recorder == nil {
		return
	}
	auditCtx, cancel := httpx.DetachedFrom(ctx, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID: f.TenantID,
		Action:   audit.ActionFilePurge,
		Resource: audit.ResourceFile,
		Result:   audit.ResultSuccess,
		Reason:   "purged_file:" + f.ID,
	}
	if err := recorder.Record(auditCtx, event); err != nil {
		logx.WithContext(ctx).Errorf("写入文件物理清理审计失败: %v", err)
	}
}
