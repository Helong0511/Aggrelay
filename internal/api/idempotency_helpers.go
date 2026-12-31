package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/idempotency"
	"aggrelay/internal/storage"
)

// cleanupObject 删除临时或残留对象；失败只记运行日志，不改变主流程响应。
func cleanupObject(ctx context.Context, objects fileObjects, key string) {
	if err := objects.DeleteObject(ctx, key); err != nil && !errors.Is(err, storage.ErrNotFound) {
		logx.WithContext(ctx).Errorf("清理对象 %s 失败: %v", key, err)
	}
}

// completeClaim 用独立超时写回幂等响应快照；写回失败保留占位直到租约过期。
func completeClaim(r *http.Request, store idempotency.Store, now time.Time, retention time.Duration,
	id string, status int, contentType string, body []byte, label string,
) {
	ctx, cancel := httpx.DetachedContext(r, finishTimeout)
	defer cancel()
	if err := store.Complete(ctx, id, status, contentType, body, now.Add(retention)); err != nil {
		logx.WithContext(r.Context()).Errorf("写回%s幂等结果失败: %v", label, err)
	}
}

// releaseClaim 用独立超时释放处理中占位，允许客户端用同一键重试。
func releaseClaim(ctx context.Context, store idempotency.Store, id, label string) {
	ctx, cancel := context.WithTimeout(ctx, finishTimeout)
	defer cancel()
	if err := store.Release(ctx, id); err != nil {
		logx.WithContext(ctx).Errorf("释放%s幂等记录失败: %v", label, err)
	}
}

// recordIdempotencyConflict 记录幂等键复用审计。
func recordIdempotencyConflict(r *http.Request, rec audit.Recorder, claims *auth.Claims, scope, key string) {
	if rec == nil {
		return
	}
	ctx, cancel := httpx.DetachedAuditContext(r)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    audit.ActionIdempotencyConflict,
		Resource:  audit.ResourceIdempotency,
		Result:    audit.ResultFailure,
		Reason:    "scope:" + scope + " key:" + key,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := rec.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入幂等冲突审计失败: %v", err)
	}
}
