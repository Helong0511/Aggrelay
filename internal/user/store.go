// Package user 提供租户隔离的用户查询与创建。
package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// StatusActive 是允许登录的唯一用户状态。
	StatusActive = "active"
	// StatusPending 是等待激活状态。
	StatusPending = "pending"
	// StatusFrozen 是平台冻结状态。
	StatusFrozen = "frozen"
	// StatusDisabled 是管理员禁用状态。
	StatusDisabled = "disabled"
	// StatusClosing 是注销处理中状态。
	StatusClosing = "closing"
	// StatusClosed 是已注销状态。
	StatusClosed = "closed"
	// StatusLocked 是管理员设置的锁定状态。
	StatusLocked = "locked"
	// MaxLoginFailures 是触发临时登录锁定的连续失败次数。
	MaxLoginFailures = 5
	// LockDuration 是登录失败达到阈值后的默认锁定时长。
	LockDuration = 15 * time.Minute
	// MinUsernameLength 是用户名字节长度下限。
	MinUsernameLength = 3
	// MaxUsernameLength 是用户名字节长度上限。
	MaxUsernameLength = 128
	// MaxListLimit 是用户列表单页条数硬上限。
	MaxListLimit = 500
)

// NormalizeUsername 去除首尾空白并转小写，仅允许 ASCII 字母、数字与 . _ -。
// 用户名按小写存储与查询，非 ASCII 字符直接拒绝，避免同形字符产生重复账号。
func NormalizeUsername(raw string) (string, bool) {
	username := strings.ToLower(strings.TrimSpace(raw))
	if len(username) < MinUsernameLength || len(username) > MaxUsernameLength {
		return "", false
	}
	for _, c := range username {
		allowed := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !allowed {
			return "", false
		}
	}
	return username, true
}

var (
	// ErrNotFound 表示用户不存在；调用方不得据此区分租户或用户名。
	ErrNotFound = errors.New("用户不存在")
	// ErrInvalidArgument 表示查询或写入参数无效。
	ErrInvalidArgument = errors.New("用户参数无效")
	// ErrConflict 表示同一租户内用户名已存在。
	ErrConflict = errors.New("用户名已存在")
	// ErrClosedIdentity 表示用户名或邮箱属于已注销账户，不能再次注册。
	ErrClosedIdentity = errors.New("已注销账户不能再次注册")
	// ErrSessionInvalid 表示用户、租户状态或安全纪元不再允许当前会话继续使用。
	ErrSessionInvalid = errors.New("会话已失效")
)

// User 是登录所需的最小用户视图。
type User struct {
	ID                  string
	TenantID            string
	Username            string
	PasswordHash        string
	Status              string
	SecurityEpoch       int64
	FailedLoginAttempts int
	LockedUntil         *time.Time
}

// Active 表示用户是否允许登录。
func (u *User) Active() bool { return u.Status == StatusActive }

// IsLocked 判断用户是否仍处于临时登录锁定期。
// 管理员设置的永久 locked 状态仍由 Active 拒绝，避免过期锁自动覆盖人工禁用。
func IsLocked(u *User) bool {
	return u != nil && u.LockedUntil != nil && u.LockedUntil.After(time.Now())
}

// Store 抽象用户查询与创建。
type Store interface {
	FindByUsername(ctx context.Context, tenantID, username string) (*User, error)
	Create(ctx context.Context, u *User) error
	RecordLoginFailure(ctx context.Context, tenantID, userID string, maxAttempts int, lockDuration time.Duration) error
	RecordLoginSuccess(ctx context.Context, tenantID, userID string) error
}

// ListLoginLocks 返回租户内仍处于临时登录锁定的账户。
func (s *PostgresStore) ListLoginLocks(ctx context.Context, tenantID string) ([]LoginLock, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id::text, username, status, failed_login_attempts, locked_until
FROM users
WHERE tenant_id = $1::uuid AND deleted_at IS NULL
  AND locked_until IS NOT NULL AND locked_until > now()
ORDER BY locked_until DESC, username ASC
LIMIT 200`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("查询临时登录锁定失败: %w", err)
	}
	defer rows.Close()
	out := make([]LoginLock, 0)
	for rows.Next() {
		var item LoginLock
		if err := rows.Scan(&item.ID, &item.Username, &item.Status, &item.FailedLoginAttempts, &item.LockedUntil); err != nil {
			return nil, fmt.Errorf("读取临时登录锁定失败: %w", err)
		}
		item.LockedUntil = item.LockedUntil.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// ClearLoginLock 清除临时登录锁定和失败计数，返回被解除账户的用户名。
func (s *PostgresStore) ClearLoginLock(ctx context.Context, tenantID, userID string) (string, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return "", ErrInvalidArgument
	}
	if _, err := uuid.Parse(userID); err != nil {
		return "", ErrInvalidArgument
	}
	var username string
	err := s.db.QueryRowContext(ctx, `UPDATE users
SET failed_login_attempts = 0, locked_until = NULL, updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
RETURNING username`, tenantID, userID).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("解除临时登录锁定失败: %w", err)
	}
	return username, nil
}

// HasRole 判断用户是否绑定指定角色。登录锁定提示用它区分超级管理员与其他账号。
func (s *PostgresStore) HasRole(ctx context.Context, tenantID, userID, role string) (bool, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return false, ErrInvalidArgument
	}
	if _, err := uuid.Parse(userID); err != nil {
		return false, ErrInvalidArgument
	}
	role = strings.TrimSpace(role)
	if role == "" {
		return false, ErrInvalidArgument
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM casbin_rule
WHERE ptype = 'g' AND v0 = $1 AND v1 = $2 AND v2 = $3
)`, userID, role, tenantID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("查询用户角色失败: %w", err)
	}
	return exists, nil
}

const findQuery = `SELECT id::text, tenant_id::text, username, password_hash, status, security_epoch,
failed_login_attempts, locked_until
FROM users
WHERE tenant_id = $1::uuid AND username = $2 AND deleted_at IS NULL`

// PostgresStore 基于唯一 database/sql 连接池查询用户。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// FindByUsername 按租户与用户名查询未删除用户。
func (s *PostgresStore) FindByUsername(ctx context.Context, tenantID, username string) (*User, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(username) == "" {
		return nil, ErrInvalidArgument
	}
	var u User
	var lockedUntil sql.NullTime
	err := s.db.QueryRowContext(ctx, findQuery, tenantID, username).
		Scan(&u.ID, &u.TenantID, &u.Username, &u.PasswordHash, &u.Status, &u.SecurityEpoch,
			&u.FailedLoginAttempts, &lockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}
	if lockedUntil.Valid {
		value := lockedUntil.Time.UTC()
		u.LockedUntil = &value
	}
	return &u, nil
}

const recordLoginFailureQuery = `UPDATE users
SET failed_login_attempts = CASE
      WHEN locked_until IS NOT NULL AND locked_until <= now() THEN 1
      ELSE failed_login_attempts + 1
    END,
    locked_until = CASE
      WHEN (CASE
        WHEN locked_until IS NOT NULL AND locked_until <= now() THEN 1
        ELSE failed_login_attempts + 1
      END) >= $3 THEN now() + make_interval(secs => $4::double precision)
      WHEN locked_until IS NOT NULL AND locked_until <= now() THEN NULL
      ELSE locked_until
    END,
    updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`

// RecordLoginFailure 原子累计密码失败次数；达到阈值后设置临时锁定期限。
// 已过期锁定在本次尝试中从一次失败重新计数，避免过期后立即再次锁定。
func (s *PostgresStore) RecordLoginFailure(ctx context.Context, tenantID, userID string,
	maxAttempts int, lockDuration time.Duration) error {
	if _, err := uuid.Parse(tenantID); err != nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(userID); err != nil || maxAttempts <= 0 || lockDuration <= 0 {
		return ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx, recordLoginFailureQuery, tenantID, userID,
		maxAttempts, lockDuration.Seconds())
	if err != nil {
		return fmt.Errorf("记录登录失败失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

const recordLoginSuccessQuery = `UPDATE users
SET failed_login_attempts = 0, locked_until = NULL, last_login_at = now(), updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`

// RecordLoginSuccess 清除临时登录锁定状态并更新最后登录时间。
func (s *PostgresStore) RecordLoginSuccess(ctx context.Context, tenantID, userID string) error {
	if _, err := uuid.Parse(tenantID); err != nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(userID); err != nil {
		return ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx, recordLoginSuccessQuery, tenantID, userID)
	if err != nil {
		return fmt.Errorf("记录登录成功失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

const createQuery = `INSERT INTO users (id, tenant_id, username, password_hash, status)
VALUES ($1::uuid, $2::uuid, $3, $4, $5)`

// ClosedIdentityTaken 判断用户名或邮箱是否属于已注销账户。
func (s *PostgresStore) ClosedIdentityTaken(ctx context.Context, tenantID, username, email string) (bool, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return false, ErrInvalidArgument
	}
	username = strings.ToLower(strings.TrimSpace(username))
	email = strings.TrimSpace(email)
	if username == "" && email == "" {
		return false, ErrInvalidArgument
	}
	var taken bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM users
WHERE tenant_id = $1::uuid AND status = 'closed'
  AND (
    ($2 <> '' AND username = $2)
    OR ($3 <> '' AND email <> '' AND lower(email) = lower($3))
  )
)`, tenantID, username, email).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("查询已注销账户失败: %w", err)
	}
	return taken, nil
}

// Create 写入新用户。同一租户内用户名冲突返回 ErrConflict。
// 已注销账户占用过的用户名不能再次创建。
func (s *PostgresStore) Create(ctx context.Context, u *User) error {
	if err := validateCreate(u); err != nil {
		return err
	}
	taken, err := s.ClosedIdentityTaken(ctx, u.TenantID, u.Username, "")
	if err != nil {
		return err
	}
	if taken {
		return ErrClosedIdentity
	}
	_, err = s.db.ExecContext(ctx, createQuery,
		u.ID, u.TenantID, u.Username, u.PasswordHash, u.Status)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return fmt.Errorf("创建用户失败: %w", err)
	}
	return nil
}

// Summary 是用户列表展示所需的字段，不含密码哈希。
type Summary struct {
	ID        string
	Username  string
	Status    string
	CreatedAt time.Time
	// SubjectType 是用户主体类型（platform / agent / customer / downstream）。
	// 平台用户与其它类型用户共用这张列表，分类只是展示维度，不改变租户与授权边界。
	SubjectType         string
	FailedLoginAttempts int
	LockedUntil         *time.Time
	// 用户管理列表展示字段，由 ListAllByTenant 填充。
	DisplayName   string
	Email         string
	LastLoginAt   *time.Time
	SecurityEpoch int64
	StatusReason  string
	StatusUntil   *time.Time
	DeletedAt     *time.Time
}

// LoginLock 是当前仍处于临时登录锁定的账户。
type LoginLock struct {
	ID                  string
	Username            string
	Status              string
	FailedLoginAttempts int
	LockedUntil         time.Time
}

// 列表状态过滤取值。
const (
	ListStatusActive   = StatusActive
	ListStatusPending  = StatusPending
	ListStatusFrozen   = StatusFrozen
	ListStatusDisabled = StatusDisabled
	ListStatusClosing  = StatusClosing
	ListStatusClosed   = StatusClosed
	// ListStatusLocked 允许管理员按管理员锁定状态筛选。
	ListStatusLocked = StatusLocked
)

// ListOptions 描述用户列表的过滤与游标条件。
// Limit 为请求单页条数，存储层会多取一条供调用方判断是否还有下一页。
type ListOptions struct {
	Limit    int
	Username string    // 非空时按用户名子串大小写不敏感过滤
	Status   string    // 生命周期状态；为空时不过滤
	After    time.Time // 非零时只返回排序位置在该时间与标识之后的记录
	AfterID  string    // 与 After 配对的用户标识，必须是合法 UUID
}

const listSelectQuery = `SELECT id::text, username, status, created_at, subject_type,
failed_login_attempts, locked_until
FROM users
WHERE tenant_id = $1::uuid AND deleted_at IS NULL
AND ($2 = '' OR status = $2)
AND ($3 = '' OR POSITION(lower($3) IN lower(username)) > 0)`

const listByTenantQuery = listSelectQuery + `
ORDER BY created_at DESC, id DESC
LIMIT $4`

const listByTenantAfterQuery = listSelectQuery + `
AND (created_at, id) < ($4::timestamptz, $5::uuid)
ORDER BY created_at DESC, id DESC
LIMIT $6`

// ListByTenant 返回租户内的用户摘要，按创建时间倒序、用户标识倒序稳定排序。
// SQL 强制 tenant_id 过滤；limit 限定 1..MaxListLimit；
// 非空 Username 按字面子串过滤；游标必须同时提供 After 与 AfterID。
func (s *PostgresStore) ListByTenant(ctx context.Context, tenantID string, opts ListOptions) ([]Summary, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, ErrInvalidArgument
	}
	if opts.Limit < 1 || opts.Limit > MaxListLimit {
		return nil, fmt.Errorf("%w: 单页条数必须为 1..%d", ErrInvalidArgument, MaxListLimit)
	}
	username := strings.TrimSpace(opts.Username)
	if len(username) > 128 || !utf8.ValidString(username) {
		return nil, fmt.Errorf("%w: 用户名过滤必须为不超过 128 字节的合法 UTF-8", ErrInvalidArgument)
	}
	status := strings.TrimSpace(opts.Status)
	if status != "" && !validStatus(status) {
		return nil, fmt.Errorf("%w: 状态过滤值不受支持", ErrInvalidArgument)
	}
	fetch := opts.Limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if opts.After.IsZero() {
		rows, err = s.db.QueryContext(ctx, listByTenantQuery, tenantID, status, username, fetch)
	} else {
		afterID := strings.TrimSpace(opts.AfterID)
		if _, parseErr := uuid.Parse(afterID); parseErr != nil {
			return nil, fmt.Errorf("%w: 游标用户标识必须为 UUID", ErrInvalidArgument)
		}
		rows, err = s.db.QueryContext(ctx, listByTenantAfterQuery, tenantID, status, username,
			opts.After.UTC(), afterID, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户列表失败: %w", err)
	}
	defer rows.Close()

	var out []Summary
	for rows.Next() {
		var item Summary
		var lockedUntil sql.NullTime
		if err := rows.Scan(&item.ID, &item.Username, &item.Status, &item.CreatedAt,
			&item.SubjectType, &item.FailedLoginAttempts, &lockedUntil); err != nil {
			return nil, fmt.Errorf("读取用户失败: %w", err)
		}
		if lockedUntil.Valid {
			value := lockedUntil.Time.UTC()
			item.LockedUntil = &value
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户失败: %w", err)
	}
	return out, nil
}

const findByIDQuery = `SELECT id::text, tenant_id::text, username, password_hash, status, security_epoch,
failed_login_attempts, locked_until
FROM users
WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`

// FindByID 按租户与用户标识查询未删除用户。
func (s *PostgresStore) FindByID(ctx context.Context, tenantID, id string) (*User, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, ErrInvalidArgument
	}
	var u User
	var lockedUntil sql.NullTime
	err := s.db.QueryRowContext(ctx, findByIDQuery, tenantID, id).
		Scan(&u.ID, &u.TenantID, &u.Username, &u.PasswordHash, &u.Status, &u.SecurityEpoch,
			&u.FailedLoginAttempts, &lockedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}
	if lockedUntil.Valid {
		value := lockedUntil.Time.UTC()
		u.LockedUntil = &value
	}
	return &u, nil
}

const disableQuery = `UPDATE users
SET status = 'disabled', security_epoch = security_epoch + 1, updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`

// Disable 将用户置为 disabled；不存在或已删除返回 ErrNotFound。
func (s *PostgresStore) Disable(ctx context.Context, tenantID, id string) error {
	if _, err := uuid.Parse(tenantID); err != nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(id); err != nil {
		return ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx, disableQuery, tenantID, id)
	if err != nil {
		return fmt.Errorf("禁用用户失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取禁用结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// BumpSecurityEpoch 原子递增用户安全纪元，使此前签发的全部访问令牌立即失效。
func (s *PostgresStore) BumpSecurityEpoch(ctx context.Context, tenantID, id string) error {
	if _, err := uuid.Parse(tenantID); err != nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(id); err != nil {
		return ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE users SET security_epoch = security_epoch + 1
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, id)
	if err != nil {
		return fmt.Errorf("递增用户安全纪元失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// AuthSnapshot 返回认证所需的安全纪元、用户状态与租户启用状态。
func (s *PostgresStore) AuthSnapshot(ctx context.Context, tenantID, id string) (int64, string, bool, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return 0, "", false, ErrInvalidArgument
	}
	if _, err := uuid.Parse(id); err != nil {
		return 0, "", false, ErrInvalidArgument
	}
	var (
		epoch        int64
		status       string
		tenantActive bool
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT u.security_epoch, u.status, (t.status = 'active')
         FROM users u
         JOIN tenants t ON t.id = u.tenant_id
         WHERE u.tenant_id = $1::uuid AND u.id = $2::uuid AND u.deleted_at IS NULL`,
		tenantID, id).Scan(&epoch, &status, &tenantActive)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, ErrNotFound
	}
	if err != nil {
		return 0, "", false, fmt.Errorf("查询认证快照失败: %w", err)
	}
	return epoch, status, tenantActive, nil
}

// Check 实现 auth.SessionChecker；任何不匹配均按会话失效处理，避免泄露账号状态。
func (s *PostgresStore) Check(ctx context.Context, tenantID, id string, securityEpoch int64) error {
	epoch, status, tenantActive, err := s.AuthSnapshot(ctx, tenantID, id)
	if err != nil || securityEpoch <= 0 || epoch != securityEpoch ||
		status != StatusActive || !tenantActive {
		return ErrSessionInvalid
	}
	return nil
}

func validateCreate(u *User) error {
	if u == nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(u.ID); err != nil {
		return fmt.Errorf("%w: 用户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(u.TenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if strings.TrimSpace(u.Username) == "" || strings.TrimSpace(u.PasswordHash) == "" {
		return ErrInvalidArgument
	}
	if !validStatus(u.Status) {
		return fmt.Errorf("%w: 用户状态不受支持", ErrInvalidArgument)
	}
	return nil
}

func validStatus(status string) bool {
	switch status {
	case StatusActive, StatusPending, StatusFrozen, StatusDisabled, StatusClosing,
		StatusClosed, StatusLocked:
		return true
	default:
		return false
	}
}
