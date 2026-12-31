package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"

	"aggrelay/internal/db"
)

// DefaultOnlineWindow 是判定用户在线的活跃窗口。
const DefaultOnlineWindow = 5 * time.Minute

// 会话撤销原因码。
const (
	RevokeReasonForceLogout = "force_logout"
	RevokeReasonUserClose   = "user_close"
	RevokeReasonUserDelete  = "user_delete"
)

// Session 表示一条登录会话的只读视图。
type Session struct {
	ID         string     `json:"id"`
	SessionID  string     `json:"session_id"`
	ClientIP   string     `json:"client_ip"`
	UserAgent  string     `json:"user_agent"`
	LoginAt    time.Time  `json:"login_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Presence 是按用户聚合的在线状态。
type Presence struct {
	Online       bool       `json:"online"`
	SessionCount int        `json:"session_count"`
	LastSeenAt   *time.Time `json:"last_seen_at,omitempty"`
	LastSeenIP   string     `json:"last_seen_ip,omitempty"`
}

// SessionStore 持久化登录会话与在线活跃信息。
type SessionStore struct {
	db *sql.DB
}

// NewSessionStore 构造会话存储。
func NewSessionStore(db *sql.DB) *SessionStore {
	return &SessionStore{db: db}
}

const registerSessionQuery = `INSERT INTO user_sessions
    (id, tenant_id, user_id, session_id, client_ip, user_agent, login_at, last_seen_at, expires_at)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, NULLIF($5, '')::inet, $6, now(), now(), $7::timestamptz)
ON CONFLICT (session_id) DO NOTHING`

// Register 在签发访问令牌时登记活跃会话。
func (s *SessionStore) Register(
	ctx context.Context, tenantID, userID, sessionID, clientIP, userAgent string, expiresAt time.Time,
) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("%w: 未配置会话存储", ErrInvalidArgument)
	}
	if !validUUID(tenantID) || !validUUID(userID) || len(sessionID) < 8 || len(sessionID) > 128 ||
		len(userAgent) > 512 || expiresAt.IsZero() {
		return fmt.Errorf("%w: 会话登记参数不合法", ErrInvalidArgument)
	}
	ip := normalizeIP(clientIP)
	_, err := s.db.ExecContext(ctx, registerSessionQuery,
		uuid.NewString(), tenantID, userID, sessionID, ip, userAgent, expiresAt.UTC())
	return err
}

const touchSessionQuery = `UPDATE user_sessions SET last_seen_at = now()
WHERE tenant_id = $1::uuid AND user_id = $2::uuid AND session_id = $3
  AND revoked_at IS NULL AND expires_at > now()
  AND last_seen_at < now() - interval '15 seconds'`

// TouchSession 实现 auth.SessionToucher，限频刷新活跃时间，避免每个请求都写库。
func (s *SessionStore) TouchSession(ctx context.Context, tenantID, userID, sessionID string) error {
	if s == nil || s.db == nil || !validUUID(tenantID) || !validUUID(userID) || sessionID == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, touchSessionQuery, tenantID, userID, sessionID)
	return err
}

const revokeSessionsQuery = `UPDATE user_sessions
SET revoked_at = now(), revoke_reason = $4
WHERE tenant_id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL`

// RevokeUser 撤销指定用户的全部活跃会话，返回撤销条数。
func (s *SessionStore) RevokeUser(ctx context.Context, tenantID, userID, reason string) (int64, error) {
	if s == nil || s.db == nil || !validUUID(tenantID) || !validUUID(userID) {
		return 0, fmt.Errorf("%w: 会话撤销参数不合法", ErrInvalidArgument)
	}
	if len(reason) > 128 {
		return 0, fmt.Errorf("%w: 撤销原因过长", ErrInvalidArgument)
	}
	res, err := s.db.ExecContext(ctx, revokeSessionsQuery, tenantID, userID, nil, reason)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RevokeUserWithEpoch 在单个事务内抬升安全纪元并撤销全部会话，
// 保证旧 JWT 立即失效且在线状态同步归零。
func (s *SessionStore) RevokeUserWithEpoch(
	ctx context.Context, tenantID, userID, reason string,
) (int64, int64, error) {
	if s == nil || s.db == nil || !validUUID(tenantID) || !validUUID(userID) {
		return 0, 0, fmt.Errorf("%w: 会话撤销参数不合法", ErrInvalidArgument)
	}
	if len(reason) > 128 {
		return 0, 0, fmt.Errorf("%w: 撤销原因过长", ErrInvalidArgument)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var locked string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM tenants WHERE id = $1::uuid FOR UPDATE`, tenantID).Scan(&locked); err != nil {
		return 0, 0, err
	}
	var epoch int64
	err = tx.QueryRowContext(ctx,
		`UPDATE users SET security_epoch = security_epoch + 1, updated_at = now()
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
         RETURNING security_epoch`, tenantID, userID).Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if err != nil {
		return 0, 0, err
	}
	res, err := tx.ExecContext(ctx, revokeSessionsQuery, tenantID, userID, nil, reason)
	if err != nil {
		return 0, 0, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return count, epoch, nil
}

const listSessionsQuery = `SELECT id::text, session_id, COALESCE(client_ip::text, ''), user_agent,
    login_at, last_seen_at, expires_at, revoked_at
FROM user_sessions
WHERE tenant_id = $1::uuid AND user_id = $2::uuid AND revoked_at IS NULL AND expires_at > now()
ORDER BY last_seen_at DESC LIMIT $3`

// ListByUser 返回指定用户尚未撤销且未过期的会话。
func (s *SessionStore) ListByUser(ctx context.Context, tenantID, userID string, limit int) ([]Session, error) {
	if s == nil || s.db == nil || !validUUID(tenantID) || !validUUID(userID) {
		return nil, fmt.Errorf("%w: 会话查询参数不合法", ErrInvalidArgument)
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, listSessionsQuery, tenantID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Session, 0)
	for rows.Next() {
		var item Session
		var revoked sql.NullTime
		if err := rows.Scan(&item.ID, &item.SessionID, &item.ClientIP, &item.UserAgent,
			&item.LoginAt, &item.LastSeenAt, &item.ExpiresAt, &revoked); err != nil {
			return nil, err
		}
		item.RevokedAt = nullableTime(revoked)
		out = append(out, item)
	}
	return out, rows.Err()
}

const presenceQuery = `SELECT user_id::text, last_seen_at, COALESCE(client_ip::text, '')
FROM user_sessions
WHERE tenant_id = $1::uuid AND user_id = ANY(unnest($2::text[])::uuid[])
  AND revoked_at IS NULL AND expires_at > now() AND last_seen_at >= $3::timestamptz
ORDER BY last_seen_at DESC`

// Presence 批量计算多个用户的在线状态，避免逐用户查询产生 N+1。
func (s *SessionStore) Presence(
	ctx context.Context, tenantID string, userIDs []string, now time.Time, window time.Duration,
) (map[string]Presence, error) {
	result := make(map[string]Presence, len(userIDs))
	if s == nil || s.db == nil || !validUUID(tenantID) || len(userIDs) == 0 {
		return result, nil
	}
	if window <= 0 {
		window = DefaultOnlineWindow
	}
	ids := make([]string, 0, len(userIDs))
	for _, id := range userIDs {
		if validUUID(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return result, nil
	}
	cutoff := now.Add(-window).UTC()
	rows, err := s.db.QueryContext(ctx, presenceQuery, tenantID, db.TextArray(ids), cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, ip string
		var seen time.Time
		if err := rows.Scan(&uid, &seen, &ip); err != nil {
			return nil, err
		}
		item := result[uid]
		item.Online = true
		item.SessionCount++
		if item.LastSeenAt == nil || seen.After(*item.LastSeenAt) {
			seenUTC := seen.UTC()
			item.LastSeenAt = &seenUTC
			item.LastSeenIP = ip
		}
		result[uid] = item
	}
	return result, rows.Err()
}

// DeleteUserSessions 在用户删除事务中物理清理会话记录。
func (s *SessionStore) DeleteUserSessions(ctx context.Context, tx *sql.Tx, tenantID, userID string) error {
	if s == nil || !validUUID(tenantID) || !validUUID(userID) {
		return fmt.Errorf("%w: 会话清理参数不合法", ErrInvalidArgument)
	}
	_, err := tx.ExecContext(ctx,
		`DELETE FROM user_sessions WHERE tenant_id = $1::uuid AND user_id = $2::uuid`, tenantID, userID)
	return err
}

// CleanupExpired 清理已过期超过 7 天的会话记录，供定时任务调用。
func (s *SessionStore) CleanupExpired(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM user_sessions WHERE expires_at < $1::timestamptz`,
		now.Add(-7*24*time.Hour).UTC())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func normalizeIP(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ip := net.ParseIP(raw); ip != nil {
		return ip.String()
	}
	return ""
}

func validUUID(value string) bool {
	_, err := uuid.Parse(value)
	return err == nil
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	out := value.Time.UTC()
	return &out
}
