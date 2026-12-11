// Package registration 提供注册申请存储与审批。
package registration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// StatusPending 表示等待审核。
	StatusPending = "pending"
	// StatusApproved 表示审核通过并已创建账号。
	StatusApproved = "approved"
	// StatusRejected 表示审核驳回。
	StatusRejected = "rejected"

	// DefaultListLimit 是审核列表默认返回条数。
	DefaultListLimit = 100
	// MaxListLimit 是审核列表最大返回条数。
	MaxListLimit = 200
)

var (
	// ErrNotFound 表示申请不存在或不属于当前租户。
	ErrNotFound = errors.New("注册申请不存在")
	// ErrNotPending 表示申请已被处理，不能重复审批。
	ErrNotPending = errors.New("注册申请不在待审核状态")
	// ErrPendingExists 表示同一用户名已有待审核申请。
	ErrPendingExists = errors.New("该用户名已有待审核的注册申请")
	// ErrUsernameTaken 表示用户名已被占用。
	ErrUsernameTaken = errors.New("用户名已存在")
	// ErrClosedIdentity 表示用户名或邮箱属于已注销账户，不能再次注册。
	ErrClosedIdentity = errors.New("已注销账户不能再次注册")
)

// Request 是一条注册申请。
type Request struct {
	ID           string
	TenantID     string
	Username     string
	Email        string
	PasswordHash string
	Status       string
	SubmittedAt  time.Time
	SubmittedIP  string
	UserAgent    string
	ReviewedBy   string
	ReviewedAt   *time.Time
	ReviewNote   string
}

// ApprovedUser 是审批通过后创建的账号信息（不含密码哈希）。
type ApprovedUser struct {
	ID       string
	Username string
	Email    string
}

// ListOptions 描述审核列表的过滤与游标条件。
type ListOptions struct {
	Status  string    // pending / approved / rejected；为空表示全部状态
	Limit   int       // 1..MaxListLimit，超出或未指定时取 DefaultListLimit
	After   time.Time // 非零时只返回排序位置在该时间与标识之后的记录
	AfterID string    // 与 After 配对的申请标识，必须是合法 UUID
	Query   string    // 按申请用户名模糊查询；为空表示不过滤
}

// Store 抽象注册申请读写。
type Store interface {
	Create(ctx context.Context, req *Request) error
	List(ctx context.Context, tenantID string, opts ListOptions) ([]Request, error)
	Approve(ctx context.Context, tenantID, id, reviewerID string, now time.Time) (*ApprovedUser, error)
	Reject(ctx context.Context, tenantID, id, reviewerID, note string, now time.Time) error
}

// PostgresStore 基于 database/sql 连接池。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

const createQuery = `INSERT INTO registration_requests
    (id, tenant_id, username, email, password_hash, status, submitted_ip, user_agent)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, 'pending', NULLIF($6, '')::inet, $7)`

// Create 写入一条待审核申请。同一租户同一用户名已有待审核申请时返回 ErrPendingExists。
func (s *PostgresStore) Create(ctx context.Context, req *Request) error {
	if req == nil {
		return errors.New("注册申请不能为空")
	}
	_, err := s.db.ExecContext(ctx, createQuery,
		req.ID, req.TenantID, req.Username, req.Email, req.PasswordHash, req.SubmittedIP, req.UserAgent)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrPendingExists
		}
		return fmt.Errorf("创建注册申请失败: %w", err)
	}
	return nil
}

const listSelectQuery = `SELECT id::text, tenant_id::text, username, email, password_hash, status,
    submitted_at, COALESCE(host(submitted_ip), ''), user_agent,
    COALESCE(reviewed_by::text, ''), reviewed_at, review_note
FROM registration_requests
WHERE tenant_id = $1::uuid AND ($2 = '' OR status = $2)
  AND ($3 = '' OR username ILIKE $3 ESCAPE '\')`

const listQuery = listSelectQuery + `
ORDER BY submitted_at DESC, id DESC
LIMIT $4`

const listAfterQuery = listSelectQuery + `
AND (submitted_at, id) < ($4::timestamptz, $5::uuid)
ORDER BY submitted_at DESC, id DESC
LIMIT $6`

func likeContains(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, `\`, `\\`)
	raw = strings.ReplaceAll(raw, `%`, `\%`)
	raw = strings.ReplaceAll(raw, `_`, `\_`)
	return "%" + raw + "%"
}

// List 按租户查询注册申请，status 为空表示全部状态；
// 按提交时间倒序、申请标识倒序稳定排序，支持键集游标分页。
func (s *PostgresStore) List(ctx context.Context, tenantID string, opts ListOptions) ([]Request, error) {
	limit := opts.Limit
	if limit <= 0 || limit > MaxListLimit {
		limit = DefaultListLimit
	}
	status := strings.TrimSpace(opts.Status)
	query := likeContains(opts.Query)
	fetch := limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if opts.After.IsZero() {
		rows, err = s.db.QueryContext(ctx, listQuery, tenantID, status, query, fetch)
	} else {
		afterID := strings.TrimSpace(opts.AfterID)
		if _, parseErr := uuid.Parse(afterID); parseErr != nil {
			return nil, fmt.Errorf("%w: 游标申请标识必须为 UUID", ErrNotFound)
		}
		rows, err = s.db.QueryContext(ctx, listAfterQuery, tenantID, status, query,
			opts.After.UTC(), afterID, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询注册申请失败: %w", err)
	}
	defer rows.Close()

	var out []Request
	for rows.Next() {
		var (
			r          Request
			reviewedAt sql.NullTime
		)
		if err := rows.Scan(&r.ID, &r.TenantID, &r.Username, &r.Email, &r.PasswordHash, &r.Status,
			&r.SubmittedAt, &r.SubmittedIP, &r.UserAgent,
			&r.ReviewedBy, &reviewedAt, &r.ReviewNote); err != nil {
			return nil, fmt.Errorf("读取注册申请失败: %w", err)
		}
		if reviewedAt.Valid {
			t := reviewedAt.Time
			r.ReviewedAt = &t
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历注册申请失败: %w", err)
	}
	// 多取一条供调用方判断是否还有下一页，不在存储层截断。
	return out, nil
}

const lockQuery = `SELECT username, email, password_hash, status
FROM registration_requests
WHERE tenant_id = $1::uuid AND id = $2::uuid
FOR UPDATE`

const insertUserQuery = `INSERT INTO users (id, tenant_id, username, password_hash, status, email, display_name)
VALUES ($1::uuid, $2::uuid, $3, $4, 'active', $5, $3)`

const approveQuery = `UPDATE registration_requests
SET status = 'approved', reviewed_by = $3::uuid, reviewed_at = $4, updated_at = $4
WHERE tenant_id = $1::uuid AND id = $2::uuid`

// Approve 在同一事务内锁定申请、创建 active 用户并标记通过。
func (s *PostgresStore) Approve(ctx context.Context, tenantID, id, reviewerID string, now time.Time) (*ApprovedUser, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启审批事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		username     string
		email        string
		passwordHash string
		status       string
	)
	err = tx.QueryRowContext(ctx, lockQuery, tenantID, id).
		Scan(&username, &email, &passwordHash, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("锁定注册申请失败: %w", err)
	}
	if status != StatusPending {
		return nil, ErrNotPending
	}
	var closedTaken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM users
WHERE tenant_id = $1::uuid AND status = 'closed'
  AND (
    username = $2
    OR ($3 <> '' AND email <> '' AND lower(email) = lower($3))
  )
)`, tenantID, username, strings.TrimSpace(email)).Scan(&closedTaken); err != nil {
		return nil, fmt.Errorf("查询已注销账户失败: %w", err)
	}
	if closedTaken {
		return nil, ErrClosedIdentity
	}

	userID := uuid.NewString()
	if _, err := tx.ExecContext(ctx, insertUserQuery, userID, tenantID, username, passwordHash, strings.TrimSpace(email)); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrUsernameTaken
		}
		return nil, fmt.Errorf("创建用户失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, approveQuery, tenantID, id, reviewerID, now); err != nil {
		return nil, fmt.Errorf("更新注册申请失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交审批事务失败: %w", err)
	}
	return &ApprovedUser{ID: userID, Username: username, Email: email}, nil
}

const rejectQuery = `UPDATE registration_requests
SET status = 'rejected', reviewed_by = $3::uuid, reviewed_at = $4, review_note = $5, updated_at = $4
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'pending'`

// Reject 标记申请为驳回。申请不存在或已被处理时返回 ErrNotPending。
func (s *PostgresStore) Reject(ctx context.Context, tenantID, id, reviewerID, note string, now time.Time) error {
	if len(note) > 500 {
		note = note[:500]
	}
	result, err := s.db.ExecContext(ctx, rejectQuery, tenantID, id, reviewerID, now, note)
	if err != nil {
		return fmt.Errorf("驳回注册申请失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取驳回结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotPending
	}
	return nil
}
