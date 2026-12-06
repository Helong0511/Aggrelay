package fileretention

// 本文件实现磁盘对账：比对 files 表与磁盘正式对象，
// 清理无元数据引用且超过宽限期的孤儿对象，并统计元数据指向缺失对象的数量。
// 对账只删除磁盘孤儿对象，绝不删除元数据，避免挂载异常导致误删用户数据。
// 包级说明统一放在 retention.go，避免 go doc 拼接出重复的包文档。

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/filemeta"
	"aggrelay/internal/httpx"
)

const (
	// DefaultOrphanGrace 是孤儿对象的最小存在时长，覆盖上传改名到元数据写入之间的窗口。
	DefaultOrphanGrace = 24 * time.Hour
	// DefaultReconcileInterval 是磁盘对账任务的默认运行间隔。
	DefaultReconcileInterval = 6 * time.Hour
)

// ObjectScanner 抽象正式对象遍历。
type ObjectScanner interface {
	WalkObjects(ctx context.Context, fn func(key string, modTime time.Time) error) error
}

// MetaKeyStore 抽象元数据对象键枚举与存在性判断。
type MetaKeyStore interface {
	ListObjectKeys(ctx context.Context, afterKey string, limit int) ([]string, error)
	ExistsObjectKey(ctx context.Context, objectKey string) (bool, error)
}

// ReconcileOnce 执行一轮对账，返回删除的孤儿对象数与元数据指向缺失对象的数量。
// 先枚举元数据键，再遍历磁盘：磁盘有而元数据无且超过宽限期的对象，删除前逐条复核
// 引用仍不存在才删除；元数据有而磁盘无只计数并记日志，留待人工核查。
func ReconcileOnce(ctx context.Context, meta MetaKeyStore, objects ObjectDeleter, scanner ObjectScanner,
	recorder audit.Recorder, grace time.Duration, batch int) (orphans, missing int) {
	if meta == nil || objects == nil || scanner == nil {
		return 0, 0
	}
	if grace <= 0 {
		grace = DefaultOrphanGrace
	}
	if batch < 1 || batch > filemeta.MaxObjectKeyBatch {
		batch = filemeta.DefaultObjectKeyBatch
	}
	cutoff := time.Now().Add(-grace)

	// 先收集磁盘对象，再删去仍被元数据引用的键，剩余即候选孤儿。
	disk := make(map[string]time.Time)
	if err := scanner.WalkObjects(ctx, func(key string, modTime time.Time) error {
		disk[key] = modTime
		return nil
	}); err != nil {
		if ctx.Err() == nil {
			logx.Errorf("遍历磁盘对象失败: %v", err)
		}
		return 0, 0
	}

	afterKey := ""
	for {
		if ctx.Err() != nil {
			return orphans, missing
		}
		keys, err := meta.ListObjectKeys(ctx, afterKey, batch)
		if err != nil {
			logx.Errorf("枚举元数据对象键失败: %v", err)
			return orphans, missing
		}
		for _, key := range keys {
			if _, ok := disk[key]; ok {
				delete(disk, key)
				continue
			}
			missing++
		}
		if len(keys) < batch {
			break
		}
		afterKey = keys[len(keys)-1]
	}
	if missing > 0 {
		logx.Errorf("发现 %d 个元数据引用的磁盘对象缺失，需人工核查", missing)
	}

	for key, modTime := range disk {
		if ctx.Err() != nil {
			return orphans, missing
		}
		if modTime.After(cutoff) {
			continue
		}
		// 删除前复核：对账开始后新写入的元数据可能已引用该对象。
		referenced, err := meta.ExistsObjectKey(ctx, key)
		if err != nil {
			logx.Errorf("复核对象引用 %s 失败: %v", key, err)
			continue
		}
		if referenced {
			continue
		}
		if err := objects.DeleteObject(ctx, key); err != nil {
			logx.Errorf("删除孤儿对象 %s 失败: %v", key, err)
			continue
		}
		orphans++
		recordOrphanPurge(ctx, recorder, key)
	}
	return orphans, missing
}

// RunReconcile 周期性执行磁盘对账，直到上下文取消。启动时先执行一轮。
func RunReconcile(ctx context.Context, meta MetaKeyStore, objects ObjectDeleter, scanner ObjectScanner,
	recorder audit.Recorder, interval, grace time.Duration, batch int) {
	if meta == nil || objects == nil || scanner == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultReconcileInterval
	}
	if grace <= 0 {
		grace = DefaultOrphanGrace
	}

	run := func() {
		orphans, missing := ReconcileOnce(ctx, meta, objects, scanner, recorder, grace, batch)
		if orphans > 0 || missing > 0 {
			logx.Infof("磁盘对账完成：清理孤儿对象 %d 个，缺失对象 %d 个", orphans, missing)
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

// recordOrphanPurge 记录孤儿对象清理审计；租户标识取自对象键首段，非法时不写审计。
func recordOrphanPurge(ctx context.Context, recorder audit.Recorder, key string) {
	if recorder == nil {
		return
	}
	tenantID := tenantFromObjectKey(key)
	if tenantID == "" {
		return
	}
	auditCtx, cancel := httpx.DetachedFrom(ctx, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID: tenantID,
		Action:   audit.ActionFilePurge,
		Resource: audit.ResourceFile,
		Result:   audit.ResultSuccess,
		Reason:   "reconciled_orphan:" + key,
	}
	if err := recorder.Record(auditCtx, event); err != nil {
		logx.WithContext(ctx).Errorf("写入孤儿对象清理审计失败: %v", err)
	}
}

// tenantFromObjectKey 从 <tenant>/<年月>/<uuid> 对象键解析租户标识，非法时返回空串。
func tenantFromObjectKey(key string) string {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 {
		return ""
	}
	if _, err := uuid.Parse(parts[0]); err != nil {
		return ""
	}
	return parts[0]
}
