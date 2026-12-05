package event

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	// DefaultRetention 是终态事件默认保留时长，须覆盖最大重试与对账窗口。
	DefaultRetention = 30 * 24 * time.Hour
	// DefaultCleanupInterval 是过期事件清理任务的默认运行间隔。
	DefaultCleanupInterval = time.Hour
	// DefaultPurgeBatch 是单批物理清理条数，限制单次删除的锁范围。
	DefaultPurgeBatch = 500
)

// RunCleanup 周期性物理清理超过保留期的已投递与死信事件。
// 启动时先执行一轮，之后按 interval 运行，直到上下文取消。
func RunCleanup(ctx context.Context, store *PostgresStore, interval, retention time.Duration, batch int) {
	if store == nil || interval <= 0 || retention <= 0 || batch <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		purgeOnce(ctx, store, retention, batch)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func purgeOnce(ctx context.Context, store *PostgresStore, retention time.Duration, batch int) {
	cutoff := time.Now().UTC().Add(-retention)
	removed, err := store.PurgeBefore(ctx, cutoff, batch)
	if err != nil {
		logx.Errorf("清理过期事件失败: %v", err)
		return
	}
	if removed > 0 {
		logx.Infof("已清理 %d 条过期事件", removed)
	}
}
