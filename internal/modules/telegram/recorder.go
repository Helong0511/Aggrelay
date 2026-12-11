package telegram

import (
	"context"
	"strings"

	"aggrelay/internal/audit"
)

type hookRecorder struct {
	inner audit.Recorder
	svc   *Service
}

// WrapRecorder 在审计写入后异步推送操作通知。通知失败不影响审计结果。
func WrapRecorder(inner audit.Recorder, svc *Service) audit.Recorder {
	if inner == nil || svc == nil {
		return inner
	}
	return &hookRecorder{inner: inner, svc: svc}
}

func (r *hookRecorder) Record(ctx context.Context, e audit.Event) error {
	err := r.inner.Record(ctx, e)
	if err == nil {
		r.svc.enqueueFiltered(ctx, e)
	}
	return err
}

func (s *Service) enqueueFiltered(ctx context.Context, e audit.Event) {
	if e.SkipNotify {
		return
	}
	if strings.HasPrefix(e.Action, "telegram.") || e.Action == audit.ActionNotificationRead || e.Action == audit.ActionFileUploadChunk {
		return
	}
	entry, err := s.snapshot(ctx, e.TenantID)
	if err != nil || entry.settings == nil || !entry.settings.Enabled {
		return
	}
	// 登录锁定属于安全事件，即使失败通知关闭也要发出。
	if e.Action != audit.ActionLoginLock && !resultAllowed(entry.settings, e.Result) {
		return
	}
	s.EnqueueOperation(e)
}
