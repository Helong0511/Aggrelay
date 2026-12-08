package upload

// 本文件实现过期会话清理：标记 expired 并删除分片目录。
// 分片残留只由本任务负责，staging 清理与磁盘对账不触碰 chunks 目录。
// 包级说明统一放在 store.go，避免 go doc 拼接出重复的包文档。

import (
	"aggrelay/internal/audit"
	"context"
	"time"

	"aggrelay/internal/httpx"
	"github.com/zeromicro/go-zero/core/logx"
)

// DefaultCleanupInterval 是过期会话清理任务的默认运行间隔。
const DefaultCleanupInterval = time.Hour

// ChunkRemover 抽象分片目录删除。
type ChunkRemover interface {
	RemoveChunks(ctx context.Context, tenantID, uploadID string) error
}

// RunCleanup 周期性清理过期上传会话，直到上下文取消。启动时先执行一轮。
// 单个会话清理失败只记运行日志并继续，留待下一轮重试。
func RunCleanup(ctx context.Context, store Store, remover ChunkRemover, recorder audit.Recorder,
	interval time.Duration, batch int) {
	if store == nil || remover == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultCleanupInterval
	}
	if batch < 1 || batch > MaxCleanupBatch {
		batch = DefaultCleanupBatch
	}

	run := func() {
		removed := CleanupOnce(ctx, store, remover, recorder, batch)
		if removed > 0 {
			logx.Infof("清理过期上传会话 %d 个", removed)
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

// CleanupOnce 执行一轮过期清理，返回成功删除分片目录的会话数。
// uploading 必须先 MarkExpired 抢占；已是 expired 的会话直接重试幂等删盘，
// 避免首次删除失败后永久遗留分片。
func CleanupOnce(ctx context.Context, store Store, remover ChunkRemover, recorder audit.Recorder, batch int) int {
	if store == nil || remover == nil {
		return 0
	}
	if batch < 1 || batch > MaxCleanupBatch {
		batch = DefaultCleanupBatch
	}
	sessions, err := store.ListExpired(ctx, time.Now(), batch)
	if err != nil {
		logx.Errorf("查询过期上传会话失败: %v", err)
		return 0
	}

	removed := 0
	for _, session := range sessions {
		if ctx.Err() != nil {
			return removed
		}
		claimed, err := store.MarkExpired(ctx, session.TenantID, session.ID)
		if err != nil {
			logx.Errorf("标记上传会话过期失败 upload=%s: %v", session.ID, err)
			continue
		}
		if !claimed && session.Status != StatusExpired {
			continue
		}
		if err := remover.RemoveChunks(ctx, session.TenantID, session.ID); err != nil {
			logx.Errorf("删除过期会话分片目录失败 upload=%s: %v", session.ID, err)
			// ListExpired 会再次返回 expired 会话，下一轮继续重试。
			continue
		}
		recordExpired(ctx, recorder, session)
		removed++
	}
	return removed
}

// recordExpired 记录会话过期审计；失败只记运行日志。
func recordExpired(ctx context.Context, recorder audit.Recorder, session *ExpiredSession) {
	if recorder == nil {
		return
	}
	auditCtx, cancel := httpx.DetachedFrom(ctx, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID: session.TenantID,
		Action:   audit.ActionFileUploadExpire,
		Resource: audit.ResourceFile,
		Result:   audit.ResultSuccess,
		Reason:   "expired_upload:" + session.ID,
	}
	if err := recorder.Record(auditCtx, event); err != nil {
		logx.WithContext(ctx).Errorf("写入会话过期审计失败: %v", err)
	}
}
