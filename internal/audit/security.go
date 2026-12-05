package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

const (
	// EventAuthFailure 表示认证失败（缺少、非法或校验不通过的令牌）。
	EventAuthFailure = "auth.failure"
	// EventRateLimit 表示请求被限流拒绝。
	EventRateLimit = "ratelimit.reject"

	// DefaultSecurityRetention 是安全事件的默认保留期。
	DefaultSecurityRetention = 90 * 24 * time.Hour
	// securityCleanupInterval 是过期安全事件的清理周期。
	securityCleanupInterval = time.Hour
	// securityCleanupBatch 是单次清理的最大记录数。
	securityCleanupBatch = 1000
)

// ErrInvalidSecurityEvent 表示安全事件缺少必要字段或取值非法。
var ErrInvalidSecurityEvent = errors.New("安全事件无效")

// SecurityEvent 是一条安全事件。认证失败与限流拒绝发生在解析租户之前，
// 因此 TenantID 与 UserID 允许为空；不得包含令牌、密码或请求体。
type SecurityEvent struct {
	ID        string
	TenantID  string
	UserID    string
	EventType string
	Method    string
	Route     string
	Reason    string
	ClientIP  string
	UserAgent string
	RequestID string
}

// SecurityRecorder 记录安全事件。失败不得阻断主业务响应。
type SecurityRecorder interface {
	RecordSecurity(ctx context.Context, e SecurityEvent) error
}

const insertSecurityQuery = `INSERT INTO security_events
(id, tenant_id, user_id, event_type, method, route, reason, client_ip, user_agent, request_id)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::inet, $9, $10)`

// PostgresSecurityRecorder 将安全事件同步写入 PostgreSQL。
type PostgresSecurityRecorder struct {
	db *sql.DB
}

// NewPostgresSecurityRecorder 使用进程内唯一连接池构造安全事件记录器。
func NewPostgresSecurityRecorder(db *sql.DB) *PostgresSecurityRecorder {
	return &PostgresSecurityRecorder{db: db}
}

// RecordSecurity 写入一条安全事件。事件非法时返回错误，由调用方决定是否忽略。
func (r *PostgresSecurityRecorder) RecordSecurity(ctx context.Context, e SecurityEvent) error {
	if err := normalizeSecurityEvent(&e); err != nil {
		return err
	}

	var tenantID any
	if e.TenantID != "" {
		tenantID = e.TenantID
	}
	var userID any
	if e.UserID != "" {
		userID = e.UserID
	}
	var clientIP any
	if e.ClientIP != "" {
		clientIP = e.ClientIP
	}

	if _, err := r.db.ExecContext(ctx, insertSecurityQuery,
		e.ID, tenantID, userID, e.EventType, e.Method, e.Route, e.Reason,
		clientIP, truncate(e.UserAgent, 512), truncate(e.RequestID, 128),
	); err != nil {
		return fmt.Errorf("写入安全事件失败: %w", err)
	}
	return nil
}

// DeleteBefore 批量删除 created_at 早于 before 的安全事件。
func (r *PostgresSecurityRecorder) DeleteBefore(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = securityCleanupBatch
	}
	result, err := r.db.ExecContext(ctx, deleteSecurityQuery, before, limit)
	if err != nil {
		return 0, fmt.Errorf("清理安全事件失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取安全事件清理数量失败: %w", err)
	}
	return affected, nil
}

const deleteSecurityQuery = `DELETE FROM security_events
WHERE id IN (
    SELECT id FROM security_events WHERE created_at < $1 ORDER BY created_at LIMIT $2
)`

// RunSecurityCleanup 按保留期周期删除过期安全事件，直到上下文取消。启动时先清理一次。
func RunSecurityCleanup(ctx context.Context, recorder *PostgresSecurityRecorder, interval, retention time.Duration) {
	if recorder == nil {
		return
	}
	if interval <= 0 {
		interval = securityCleanupInterval
	}
	if retention <= 0 {
		retention = DefaultSecurityRetention
	}
	cleanup := func() {
		removed, err := recorder.DeleteBefore(ctx, time.Now().Add(-retention), securityCleanupBatch)
		if err != nil {
			if ctx.Err() == nil {
				logx.Errorf("清理过期安全事件失败: %v", err)
			}
			return
		}
		if removed > 0 {
			logx.Infof("清理过期安全事件 %d 条", removed)
		}
	}
	cleanup()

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
			cleanup()
		}
	}
}

// normalizeSecurityEvent 校验并规范化事件字段，禁止写入未知事件类型。
func normalizeSecurityEvent(e *SecurityEvent) error {
	switch e.EventType {
	case EventAuthFailure, EventRateLimit:
	default:
		return fmt.Errorf("%w: 事件类型不受支持", ErrInvalidSecurityEvent)
	}
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	if _, err := uuid.Parse(e.ID); err != nil {
		return fmt.Errorf("%w: 事件标识必须为 UUID", ErrInvalidSecurityEvent)
	}
	if e.TenantID != "" {
		if _, err := uuid.Parse(e.TenantID); err != nil {
			return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidSecurityEvent)
		}
	}
	if e.UserID != "" {
		if _, err := uuid.Parse(e.UserID); err != nil {
			return fmt.Errorf("%w: 用户标识必须为 UUID", ErrInvalidSecurityEvent)
		}
	}
	e.Method = truncate(e.Method, 16)
	e.Route = truncate(e.Route, 256)
	e.Reason = truncate(e.Reason, 256)
	return nil
}
