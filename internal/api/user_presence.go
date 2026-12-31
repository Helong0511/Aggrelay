// user_presence.go 提供在线会话查看、超级管理员强制下线与彻底删除用户的 HTTP 处理器。

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/user"
)

const (
	maxPresenceBodyBytes = 4096
	minDeletionReason    = 4
)

// 审计动作补充常量，与既有 user.* 动作保持同一命名空间。
const (
	ActionUserForceLogout = "user.session.force_logout"
	ActionUserDelete      = "user.delete"
)

// SessionStore 抽象在线会话查询与撤销。
type SessionStore interface {
	Register(ctx context.Context, tenantID, userID, sessionID, clientIP, userAgent string, expiresAt time.Time) error
	ListByUser(ctx context.Context, tenantID, userID string, limit int) ([]user.Session, error)
	RevokeUser(ctx context.Context, tenantID, userID, reason string) (int64, error)
	RevokeUserWithEpoch(ctx context.Context, tenantID, userID, reason string) (int64, int64, error)
	DeleteUserSessions(ctx context.Context, tx *sql.Tx, tenantID, userID string) error
	Presence(ctx context.Context, tenantID string, userIDs []string, now time.Time,
		window time.Duration) (map[string]user.Presence, error)
}

// ObjectDeleter 在用户物理删除后清理其文件对象。
type ObjectDeleter interface {
	DeleteObject(ctx context.Context, key string) error
}

// ChallengeInvalidator 在强制下线/删除后清理 MFA 挑战态。
type ChallengeInvalidator interface {
	InvalidateLoginChallenges(ctx context.Context, tenantID, userID string) error
}

// APIKeyRevoker 在强制下线/删除后吊销该用户的开放 API 密钥。
type APIKeyRevoker interface {
	RevokeKeysForUser(ctx context.Context, tenantID, userID string) (int64, error)
}

// UserPresenceHandler 处理在线会话查询与强制用户下线。
type UserPresenceHandler struct {
	db         *sql.DB
	sessions   SessionStore
	roles      RoleReader
	audit      audit.Recorder
	challenges ChallengeInvalidator
	apiKeys    APIKeyRevoker
}

// NewUserPresenceHandler 构造会话管理与强制下线处理器。
func NewUserPresenceHandler(db *sql.DB, sessions SessionStore, roles RoleReader,
	recorder audit.Recorder) (*UserPresenceHandler, error) {
	if db == nil || sessions == nil || roles == nil {
		return nil, errors.New("用户在线会话处理器依赖不能为空")
	}
	return &UserPresenceHandler{
		db: db, sessions: sessions, roles: roles, audit: recorder,
	}, nil
}

// WithSessionHooks 配置 MFA 挑战与开放 API 密钥吊销钩子。
func (h *UserPresenceHandler) WithSessionHooks(challenges ChallengeInvalidator, apiKeys APIKeyRevoker) {
	h.challenges = challenges
	h.apiKeys = apiKeys
}

type sessionsResponse struct {
	UserID   string         `json:"user_id"`
	Online   bool           `json:"online"`
	Presence user.Presence  `json:"presence"`
	Items    []user.Session `json:"items"`
}

// ListSessions GET /api/v1/users/:id/sessions。
func (h *UserPresenceHandler) ListSessions(w http.ResponseWriter, r *http.Request) {
	claims, targetID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	items, err := h.sessions.ListByUser(r.Context(), claims.TenantID, targetID, 100)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询用户在线会话失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	presence, err := h.sessions.Presence(r.Context(), claims.TenantID, []string{targetID},
		time.Now(), user.DefaultOnlineWindow)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询用户在线状态失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	info := presence[targetID]
	noStore(w)
	writeJSON(w, http.StatusOK, sessionsResponse{
		UserID: targetID, Online: info.Online, Presence: info, Items: items,
	})
}

type forceLogoutRequest struct {
	Reason string `json:"reason"`
}

type forceLogoutResponse struct {
	UserID          string `json:"user_id"`
	RevokedSessions int64  `json:"revoked_sessions"`
	SecurityEpoch   int64  `json:"security_epoch"`
}

// ForceLogout POST /api/v1/users/:id/force-logout，仅超级管理员可执行。
func (h *UserPresenceHandler) ForceLogout(w http.ResponseWriter, r *http.Request) {
	claims, targetID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	var req forceLogoutRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPresenceBodyBytes)
	if err := httpx.DecodeBody(w, r, maxPresenceBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) < minDeletionReason || len(reason) > 500 {
		writeError(w, http.StatusBadRequest, "reason_required", "操作原因至少需要 4 个字符且不超过 500 字节")
		return
	}
	if targetID == claims.UserID {
		writeError(w, http.StatusForbidden, "self_lockout_forbidden", "禁止强制下线自己")
		return
	}
	roles, err := h.roles.RolesForUser(claims.TenantID, claims.UserID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("读取强制下线操作人角色失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !hasRole(roles, "admin") {
		writeError(w, http.StatusForbidden, "forbidden", "仅超级管理员可强制用户下线")
		return
	}
	lastAdmin, err := isLastActiveAdmin(r.Context(), h.db, claims.TenantID, targetID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("检查最后超级管理员失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if lastAdmin {
		writeError(w, http.StatusForbidden, "last_admin_required", "必须保留至少一名有效超级管理员")
		return
	}
	revoked, epoch, err := h.sessions.RevokeUserWithEpoch(
		r.Context(), claims.TenantID, targetID, user.RevokeReasonForceLogout)
	if errors.Is(err, user.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("强制用户下线失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "强制下线失败，请重试")
		return
	}
	h.afterForceLogout(r, claims, targetID)
	noStore(w)
	writeJSON(w, http.StatusOK, forceLogoutResponse{
		UserID: targetID, RevokedSessions: revoked, SecurityEpoch: epoch,
	})
}

func (h *UserPresenceHandler) afterForceLogout(r *http.Request, claims *auth.Claims, targetID string) {
	ctx := r.Context()
	if h.challenges != nil {
		if err := h.challenges.InvalidateLoginChallenges(ctx, claims.TenantID, targetID); err != nil {
			logx.WithContext(ctx).Errorf("强制下线后清理 MFA 挑战失败: %v", err)
		}
	}
	if h.apiKeys != nil {
		if _, err := h.apiKeys.RevokeKeysForUser(ctx, claims.TenantID, targetID); err != nil {
			logx.WithContext(ctx).Errorf("强制下线后吊销开放 API 密钥失败: %v", err)
		}
	}
	h.recordDeletionAudit(r, claims, ActionUserForceLogout, targetID, "force_logout", "超级管理员强制用户下线")
}

func (h *UserPresenceHandler) recordDeletionAudit(r *http.Request, claims *auth.Claims,
	action, targetID, reason, detail string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedAuditContext(r)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    action,
		Resource:  audit.ResourceUser,
		Result:    audit.ResultSuccess,
		Reason:    reason,
		ClientIP:  auditIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
		Detail:    detail,
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入用户管理审计失败: %v", err)
	}
}

// issueSessionToken 统一签发访问令牌并登记在线会话；兼容测试中的最小签发器。
func issueSessionToken(r *http.Request, issuer TokenIssuer, sessions SessionStore,
	tenantID, userID, username string, securityEpoch int64, ttl time.Duration, now time.Time,
) (string, error) {
	if sessions != nil {
		if ext, ok := issuer.(interface {
			IssueForWithEpochAndSession(tenantID, userID, username, sessionID string,
				securityEpoch int64, now time.Time) (string, error)
		}); ok {
			sid := uuid.NewString()
			if err := sessions.Register(r.Context(), tenantID, userID, sid,
				auditIP(r), r.UserAgent(), now.Add(ttl)); err != nil {
				logx.WithContext(r.Context()).Errorf("登记登录会话失败: %v", err)
			}
			return ext.IssueForWithEpochAndSession(tenantID, userID, username, sid, securityEpoch, now)
		}
	}
	if ext, ok := issuer.(interface {
		IssueForWithEpoch(tenantID, userID, username string, securityEpoch int64, now time.Time) (string, error)
	}); ok {
		return ext.IssueForWithEpoch(tenantID, userID, username, securityEpoch, now)
	}
	if ext, ok := issuer.(interface {
		IssueFor(tenantID, userID, username string, now time.Time) (string, error)
	}); ok {
		return ext.IssueFor(tenantID, userID, username, now)
	}
	return issuer.Issue(tenantID, userID, now)
}

// isLastActiveAdmin 检查目标是否为租户内最后一名有效超级管理员。
func isLastActiveAdmin(ctx context.Context, db *sql.DB, tenantID, targetID string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, activeAdminCountQuery, tenantID).Scan(&count)
	if err != nil {
		return false, err
	}
	var isAdmin bool
	err = db.QueryRowContext(ctx, targetActiveAdminQuery, tenantID, targetID).Scan(&isAdmin)
	if err != nil {
		return false, err
	}
	return isAdmin && count <= 1, nil
}

// activeAdminCountQuery 与 internal/userlife/guards.go 保持同一事实源口径。
const (
	activeAdminCountQuery = `SELECT COUNT(DISTINCT u.id) FROM users u
JOIN casbin_rule r ON r.ptype = 'g' AND r.v0 = u.id::text
  AND r.v1 = 'admin' AND r.v2 = u.tenant_id::text
WHERE u.tenant_id = $1::uuid AND u.status = 'active' AND u.deleted_at IS NULL`
	targetActiveAdminQuery = `SELECT EXISTS (
SELECT 1 FROM users u
JOIN casbin_rule r ON r.ptype = 'g' AND r.v0 = u.id::text
  AND r.v1 = 'admin' AND r.v2 = u.tenant_id::text
WHERE u.tenant_id = $1::uuid AND u.id = $2::uuid
  AND u.status = 'active' AND u.deleted_at IS NULL
)`
)

// deletionTarget 描述待删除用户及其关联数据统计。
type deletionTarget struct {
	UserID    string         `json:"user_id"`
	Username  string         `json:"username"`
	Counts    map[string]int `json:"counts"`
	Preserved []string       `json:"preserved"`
}

// preservedAuditTables 是合规要求下不可删除的审计流水表。
var preservedAuditTables = []string{
	"user_status_logs", "audit_logs", "security_events",
}

// deletionStatements 按外键与依赖顺序物理删除目标用户的全部业务数据。
var deletionStatements = []struct {
	name string
	sql  string
}{
	{"user_sessions", `DELETE FROM user_sessions WHERE tenant_id = $1::uuid AND user_id = $2::uuid`},
	{"user_mfa_challenge_jtis", `DELETE FROM user_mfa_challenge_jtis WHERE tenant_id = $1::uuid AND user_id = $2::uuid`},
	{"user_mfa", `DELETE FROM user_mfa WHERE tenant_id = $1::uuid AND user_id = $2::uuid`},
	{"user_external_identities", `DELETE FROM user_external_identities WHERE tenant_id = $1::uuid AND user_id = $2::uuid`},
	{"api_endpoint_keys", `DELETE FROM api_endpoint_keys WHERE tenant_id = $1::uuid AND owner_user_id = $2::uuid`},
	{"upload_parts", `DELETE FROM upload_parts WHERE upload_id IN (
        SELECT id FROM upload_sessions WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid)`},
	{"upload_sessions", `DELETE FROM upload_sessions WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid`},
	{"task_receipts", `DELETE FROM task_receipts WHERE tenant_id = $1::uuid AND (
        submitter_user_id = $2::uuid OR task_id IN (
            SELECT id FROM tasks WHERE tenant_id = $1::uuid
              AND (assignee_user_id = $2::uuid OR creator_user_id = $2::uuid)))`},
	{"tasks", `DELETE FROM tasks WHERE tenant_id = $1::uuid
        AND (assignee_user_id = $2::uuid OR creator_user_id = $2::uuid)`},
	{"notifications", `DELETE FROM notifications WHERE tenant_id = $1::uuid AND user_id = $2::uuid`},
	{"casbin_rule", `DELETE FROM casbin_rule WHERE ptype = 'g' AND v0 = $2::text AND v2 = $1::text`},
	{"users", `DELETE FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid`},
}

const deletionPreviewQuery = `SELECT
    (SELECT count(*) FROM user_sessions WHERE tenant_id = $1::uuid AND user_id = $2::uuid),
    (SELECT count(*) FROM user_mfa WHERE tenant_id = $1::uuid AND user_id = $2::uuid),
    (SELECT count(*) FROM user_external_identities WHERE tenant_id = $1::uuid AND user_id = $2::uuid),
    (SELECT count(*) FROM api_endpoint_keys WHERE tenant_id = $1::uuid AND owner_user_id = $2::uuid),
    (SELECT count(*) FROM files WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid),
    (SELECT count(*) FROM upload_sessions WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid),
    (SELECT count(*) FROM tasks WHERE tenant_id = $1::uuid
        AND (assignee_user_id = $2::uuid OR creator_user_id = $2::uuid)),
    (SELECT count(*) FROM task_receipts WHERE tenant_id = $1::uuid AND submitter_user_id = $2::uuid),
    (SELECT count(*) FROM notifications WHERE tenant_id = $1::uuid AND user_id = $2::uuid)`

// UserDeletionHandler 处理彻底删除用户及其关联数据。
type UserDeletionHandler struct {
	db       *sql.DB
	sessions SessionStore
	roles    RoleReader
	audit    audit.Recorder
	objects  ObjectDeleter
	reload   PolicyReloader
}

// NewUserDeletionHandler 构造用户彻底删除处理器。
func NewUserDeletionHandler(db *sql.DB, sessions SessionStore, roles RoleReader,
	recorder audit.Recorder) (*UserDeletionHandler, error) {
	if db == nil || sessions == nil || roles == nil {
		return nil, errors.New("用户彻底删除处理器依赖不能为空")
	}
	return &UserDeletionHandler{db: db, sessions: sessions, roles: roles, audit: recorder}, nil
}

// WithDeletionHooks 配置文件对象清理与授权策略重载器。
func (h *UserDeletionHandler) WithDeletionHooks(objects ObjectDeleter, reload PolicyReloader) {
	h.objects = objects
	h.reload = reload
}

// Preview GET /api/v1/users/:id/delete-preview。
func (h *UserDeletionHandler) Preview(w http.ResponseWriter, r *http.Request) {
	claims, targetID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	var username string
	err := h.db.QueryRowContext(r.Context(),
		`SELECT username FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		claims.TenantID, targetID).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("查询待删除用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	var sessions, mfa, externals, apiKeys, files, uploads, tasks, receipts, notifications int
	err = h.db.QueryRowContext(r.Context(), deletionPreviewQuery, claims.TenantID, targetID).
		Scan(&sessions, &mfa, &externals, &apiKeys, &files, &uploads, &tasks, &receipts, &notifications)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("统计待删除关联数据失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, deletionTarget{
		UserID:   targetID,
		Username: username,
		Counts: map[string]int{
			"user_sessions": sessions, "user_mfa": mfa, "user_external_identities": externals,
			"api_endpoint_keys": apiKeys, "files": files, "upload_sessions": uploads,
			"tasks": tasks, "task_receipts": receipts, "notifications": notifications,
		},
		Preserved: preservedAuditTables,
	})
}

type deleteUserRequest struct {
	Reason  string `json:"reason"`
	Confirm bool   `json:"confirm"`
}

type deleteUserResponse struct {
	UserID  string         `json:"user_id"`
	Deleted map[string]int `json:"deleted"`
}

// Delete DELETE /api/v1/users/:id，仅超级管理员可执行且不可撤销。
func (h *UserDeletionHandler) Delete(w http.ResponseWriter, r *http.Request) {
	claims, targetID, ok := lifecycleRequestIdentity(w, r)
	if !ok {
		return
	}
	var req deleteUserRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxPresenceBodyBytes)
	if err := httpx.DecodeBody(w, r, maxPresenceBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation_required", "请明确确认本次物理删除")
		return
	}
	if utf8.RuneCountInString(reason) < minDeletionReason || len(reason) > 500 {
		writeError(w, http.StatusBadRequest, "reason_required", "删除原因至少需要 4 个字符且不超过 500 字节")
		return
	}
	if targetID == claims.UserID {
		writeError(w, http.StatusForbidden, "self_lockout_forbidden", "禁止删除自己")
		return
	}
	allowed, err := h.checkDeletePermission(r.Context(), claims, targetID)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("校验用户删除权限失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if allowed != "" {
		writeError(w, http.StatusForbidden, allowed, "当前账户不允许被删除")
		return
	}
	counts, keys, err := h.deleteInTransaction(r.Context(), claims.TenantID, targetID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "用户不存在")
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("彻底删除用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "彻底删除失败，事务已回滚")
		return
	}
	h.afterDelete(r, claims, targetID, reason, keys, counts)
	noStore(w)
	writeJSON(w, http.StatusOK, deleteUserResponse{UserID: targetID, Deleted: counts})
}

func (h *UserDeletionHandler) checkDeletePermission(
	ctx context.Context, claims *auth.Claims, targetID string,
) (string, error) {
	roles, err := h.roles.RolesForUser(claims.TenantID, claims.UserID)
	if err != nil {
		return "", err
	}
	if !hasRole(roles, "admin") {
		return "forbidden", nil
	}
	last, err := isLastActiveAdmin(ctx, h.db, claims.TenantID, targetID)
	if err != nil {
		return "", err
	}
	if last {
		return "last_admin_required", nil
	}
	return "", nil
}

func (h *UserDeletionHandler) deleteInTransaction(
	ctx context.Context, tenantID, userID string,
) (map[string]int, []string, error) {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var locked string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM tenants WHERE id = $1::uuid FOR UPDATE`, tenantID).Scan(&locked); err != nil {
		return nil, nil, err
	}
	var exists string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID).Scan(&exists); err != nil {
		return nil, nil, err
	}
	keys, err := collectFileKeys(ctx, tx, tenantID, userID)
	if err != nil {
		return nil, nil, err
	}
	counts := make(map[string]int, len(deletionStatements))
	for _, stmt := range deletionStatements {
		res, err := tx.ExecContext(ctx, stmt.sql, tenantID, userID)
		if err != nil {
			return nil, nil, fmt.Errorf("清理 %s 失败: %w", stmt.name, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, nil, err
		}
		counts[stmt.name] = int(n)
	}
	if counts["users"] == 0 {
		return nil, nil, sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return counts, keys, nil
}

func collectFileKeys(ctx context.Context, tx *sql.Tx, tenantID, userID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT object_key FROM files WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid`,
		tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]string, 0)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (h *UserDeletionHandler) afterDelete(r *http.Request, claims *auth.Claims, targetID, reason string,
	keys []string, counts map[string]int) {
	ctx := r.Context()
	if h.objects != nil {
		for _, key := range keys {
			if err := h.objects.DeleteObject(ctx, key); err != nil {
				logx.WithContext(ctx).Errorf("删除用户文件对象失败: key=%s err=%v", key, err)
			}
		}
	}
	if h.reload != nil {
		if err := h.reload.Reload(ctx); err != nil {
			logx.WithContext(ctx).Errorf("删除用户后重载授权策略失败: %v", err)
		}
	}
	recorder := &UserPresenceHandler{audit: h.audit}
	recorder.recordDeletionAudit(r, claims, ActionUserDelete, targetID, reason, "超级管理员彻底删除用户及全部关联数据")
}
