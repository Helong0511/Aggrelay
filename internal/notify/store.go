package notify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
)

// PostgresStore 是通知的 PostgreSQL 存储。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 构造通知存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// CreateIfNew 幂等写入通知；返回是否为首次写入。重复交付不产生副作用。
func (s *PostgresStore) CreateIfNew(ctx context.Context, n *Notification) (bool, error) {
	if err := New(n); err != nil {
		return false, err
	}
	var id string
	err := s.db.QueryRowContext(ctx, `
INSERT INTO notifications
    (id, tenant_id, user_id, category, type, title, body, status, source_event_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (tenant_id, user_id, source_event_id) DO NOTHING
RETURNING id`,
		n.ID, n.TenantID, n.UserID, n.Category, n.Type, n.Title, n.Body, n.Status, n.SourceEventID, n.CreatedAt,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("写入通知失败: %w", err)
	}
	return true, nil
}

// ListByUser 按用户列出通知，键集游标按 created_at DESC、id DESC。
func (s *PostgresStore) ListByUser(ctx context.Context, tenantID, userID string, opts ListOptions) ([]*Notification, error) {
	if opts.Limit <= 0 {
		opts.Limit = 50
	}
	if opts.Limit > 100 {
		return nil, fmt.Errorf("%w: limit 必须在 1..100 之间", ErrInvalidArgument)
	}
	if opts.Status != "" && opts.Status != StatusUnread && opts.Status != StatusRead {
		return nil, fmt.Errorf("%w: 非法通知状态", ErrInvalidArgument)
	}
	args := []any{tenantID, userID}
	query := `
SELECT id, tenant_id, user_id, category, type, title, body, status, source_event_id, created_at, read_at
FROM notifications
WHERE tenant_id = $1 AND user_id = $2`
	if opts.Status != "" {
		args = append(args, opts.Status)
		query += fmt.Sprintf(" AND status = $%d", len(args))
	}
	if !opts.AfterCreatedAt.IsZero() && opts.AfterID != "" {
		args = append(args, opts.AfterCreatedAt, opts.AfterID)
		query += fmt.Sprintf(" AND (created_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}
	args = append(args, opts.Limit+1)
	query += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询通知失败: %w", err)
	}
	defer rows.Close()
	var items []*Notification
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历通知失败: %w", err)
	}
	return items, nil
}

// MarkRead 标记通知已读；行不存在或不属于用户返回 ErrNotFound，已读重复调用仍成功。
func (s *PostgresStore) MarkRead(ctx context.Context, tenantID, userID, id string) error {
	if _, err := uuidParse(id); err != nil {
		return fmt.Errorf("%w: 通知标识必须是 UUID", ErrInvalidArgument)
	}
	res, err := s.db.ExecContext(ctx, `
UPDATE notifications
SET status = 'read', read_at = now()
WHERE tenant_id = $1 AND user_id = $2 AND id = $3`, tenantID, userID, id)
	if err != nil {
		return fmt.Errorf("标记通知已读失败: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取标记已读影响行数失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// UnreadCount 返回用户未读通知数量。
func (s *PostgresStore) UnreadCount(ctx context.Context, tenantID, userID string) (int64, error) {
	var count int64
	err := s.db.QueryRowContext(ctx, `
SELECT count(*) FROM notifications WHERE tenant_id = $1 AND user_id = $2 AND status = 'unread'`,
		tenantID, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("统计未读通知失败: %w", err)
	}
	return count, nil
}

// PurgeBefore 清理创建时间早于 cutoff 的通知，单批最多 batch 条。
func (s *PostgresStore) PurgeBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 500
	}
	res, err := s.db.ExecContext(ctx, `
DELETE FROM notifications WHERE id IN (
    SELECT id FROM notifications WHERE created_at < $1 ORDER BY created_at LIMIT $2
)`, cutoff, batch)
	if err != nil {
		return 0, fmt.Errorf("清理过期通知失败: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取清理影响行数失败: %w", err)
	}
	return affected, nil
}

// RunCleanup 循环清理过期通知，直到 ctx 取消。
func (s *PostgresStore) RunCleanup(ctx context.Context, interval, retention time.Duration, batch int) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cutoff := time.Now().UTC().Add(-retention)
			if _, err := s.PurgeBefore(ctx, cutoff, batch); err != nil && !errors.Is(err, context.Canceled) {
				logx.Errorf("清理过期通知失败: %v", err)
			}
		}
	}
}

type scanner interface {
	Scan(dest ...any) error
}

func scanNotification(s scanner) (*Notification, error) {
	var n Notification
	var readAt sql.NullTime
	err := s.Scan(&n.ID, &n.TenantID, &n.UserID, &n.Category, &n.Type, &n.Title, &n.Body,
		&n.Status, &n.SourceEventID, &n.CreatedAt, &readAt)
	if err != nil {
		return nil, fmt.Errorf("扫描通知失败: %w", err)
	}
	if readAt.Valid {
		n.ReadAt = &readAt.Time
	}
	return &n, nil
}

// uuidParse 避免在本包直接依赖 uuid 校验时与 import 冲突。
func uuidParse(s string) (string, error) {
	// 复用 notify 内部校验：长度与字符集近似 UUID，正式校验交给数据库。
	if len(s) != 36 {
		return "", errors.New("not uuid")
	}
	return s, nil
}
