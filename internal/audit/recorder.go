// Package audit 提供与运行日志分离的操作审计记录。
package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	// ActionLogin 表示登录操作。
	ActionLogin = "auth.login"
	// ActionLoginLock 表示登录失败次数过多导致账户暂时锁定。
	ActionLoginLock = "auth.login.lock"
	// ActionLoginUnlock 表示超级管理员解除临时登录锁定。
	ActionLoginUnlock = "auth.login.unlock"
	// ActionUserCreate 表示管理员创建用户操作。
	ActionUserCreate = "user.create"
	// ActionRegistrationSubmit 表示用户提交注册申请。
	ActionRegistrationSubmit = "user.register.submit"
	// ActionRegistrationApprove 表示管理员审批通过注册申请。
	ActionRegistrationApprove = "user.register.approve"
	// ActionRegistrationReject 表示管理员驳回注册申请。
	ActionRegistrationReject = "user.register.reject"
	// ActionRoleGrant 表示为用户绑定角色。
	ActionRoleGrant = "authz.role.grant"
	// ActionRoleRevoke 表示解除用户角色绑定。
	ActionRoleRevoke = "authz.role.revoke"
	// ActionPermissionGrant 表示为角色授予权限。
	ActionPermissionGrant = "authz.permission.grant"
	// ActionPermissionRevoke 表示撤销角色权限。
	ActionPermissionRevoke = "authz.permission.revoke"
	// ActionAuthzDeny 表示权限判定拒绝。
	ActionAuthzDeny = "authz.deny"
	// ActionIdempotencyConflict 表示幂等键被复用于不同请求。
	ActionIdempotencyConflict = "idempotency.conflict"
	// ActionFileUpload 表示文件上传完成。
	ActionFileUpload = "file.upload"
	// ActionFileDownload 表示文件下载完成。
	ActionFileDownload = "file.download"
	// ActionFileDelete 表示文件逻辑删除完成。
	ActionFileDelete = "file.delete"
	// ActionFilePurge 表示超过保留期的文件被物理清理。
	ActionFilePurge = "file.purge"
	// ActionFileRestore 表示逻辑删除的文件被恢复。
	ActionFileRestore = "file.restore"
	// ActionFileUploadCreate 表示创建分片上传会话。
	ActionFileUploadCreate = "file.upload.create"
	// ActionFileUploadChunk 表示成功上传一个分片。
	ActionFileUploadChunk = "file.upload.chunk"
	// ActionFileUploadCancel 表示取消分片上传会话。
	ActionFileUploadCancel = "file.upload.cancel"
	// ActionFileUploadExpire 表示分片上传会话过期。
	ActionFileUploadExpire = "file.upload.expire"
	// ActionTaskCreate 表示创建任务。
	ActionTaskCreate = "task.create"
	// ActionTaskReceiptSubmit 表示提交任务回执。
	ActionTaskReceiptSubmit = "task.receipt.submit"
	// ActionTaskAccept 表示验收通过任务回执。
	ActionTaskAccept = "task.accept"
	// ActionTaskReject 表示驳回任务回执。
	ActionTaskReject = "task.reject"
	// ActionTaskCancel 表示取消任务。
	ActionTaskCancel = "task.cancel"
	// ActionEventRetry 表示人工重试死信事件。
	ActionEventRetry = "event.retry"
	// ActionWebhookReceive 表示接收外部回调。
	ActionWebhookReceive = "webhook.receive"
	// ActionNotificationRead 表示标记通知已读。
	ActionNotificationRead = "notification.read"
	// ResourceSession 表示登录会话资源。
	ResourceSession = "session"
	// ResourceUser 表示用户资源。
	ResourceUser = "user"
	// ResourceAuthz 表示授权策略资源。
	ResourceAuthz = "authz"
	// ResourceIdempotency 表示幂等控制资源。
	ResourceIdempotency = "idempotency"
	// ResourceFile 表示文件资源。
	ResourceFile = "file"
	// ResourceTask 表示任务资源。
	ResourceTask = "task"
	// ResourceEvent 表示事件资源。
	ResourceEvent = "event"
	// ResourceWebhook 表示外部回调资源。
	ResourceWebhook = "webhook"
	// ResourceNotification 表示通知资源。
	ResourceNotification = "notification"

	// ResultSuccess 表示操作成功。
	ResultSuccess = "success"
	// ResultFailure 表示操作失败。
	ResultFailure = "failure"
)

var (
	// ErrInvalidEvent 表示审计事件缺少必要字段或取值非法。
	ErrInvalidEvent = errors.New("审计事件无效")
)

// Event 是一条审计记录，不得包含密码、令牌等敏感内容。
type Event struct {
	ID        string
	TenantID  string
	UserID    string
	Action    string
	Resource  string
	Result    string
	Reason    string
	ClientIP  string
	UserAgent string
	RequestID string
	// Username 只用于通知展示，不写入审计表。
	Username string
	// Detail 是通知里的详细说明，不写入审计表。为空时由通知按 Reason 生成可读说明。
	Detail string
	// SkipNotify 为 true 时仍写入审计，但不发送 Telegram 操作通知。
	SkipNotify bool
}

// Recorder 记录审计事件。失败不得阻断主业务。
type Recorder interface {
	Record(ctx context.Context, e Event) error
}

const insertQuery = `INSERT INTO audit_logs
(id, tenant_id, user_id, action, resource, result, reason, client_ip, user_agent, request_id)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8::inet, $9, $10)`

// PostgresRecorder 将审计事件同步写入 PostgreSQL。
type PostgresRecorder struct {
	db *sql.DB
}

// NewPostgresRecorder 使用进程内唯一连接池构造审计记录器。
func NewPostgresRecorder(db *sql.DB) *PostgresRecorder {
	return &PostgresRecorder{db: db}
}

// Record 写入一条审计事件。事件非法时返回错误，由调用方决定是否忽略。
func (r *PostgresRecorder) Record(ctx context.Context, e Event) error {
	if strings.TrimSpace(e.TenantID) == "" || strings.TrimSpace(e.Action) == "" {
		return ErrInvalidEvent
	}
	if e.Result != ResultSuccess && e.Result != ResultFailure {
		return ErrInvalidEvent
	}
	if _, err := uuid.Parse(e.TenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidEvent)
	}
	if e.ID == "" {
		e.ID = uuid.NewString()
	}

	var userID any
	if e.UserID != "" {
		if _, err := uuid.Parse(e.UserID); err != nil {
			return fmt.Errorf("%w: 用户标识必须为 UUID", ErrInvalidEvent)
		}
		userID = e.UserID
	}
	var clientIP any
	if e.ClientIP != "" {
		clientIP = e.ClientIP
	}

	if _, err := r.db.ExecContext(ctx, insertQuery,
		e.ID, e.TenantID, userID, e.Action, e.Resource, e.Result, e.Reason,
		clientIP, truncate(e.UserAgent, 512), truncate(e.RequestID, 128),
	); err != nil {
		return fmt.Errorf("写入审计日志失败: %w", err)
	}
	return nil
}

// truncate 按字符截断，避免破坏多字节 UTF-8 内容。
func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
