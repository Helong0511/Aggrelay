// Package idempotency 提供基于 PostgreSQL 唯一约束的幂等写操作支撑。
// 关键幂等只依赖数据库唯一约束与事务，Redis 不参与正确性保障。
package idempotency

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// StatusInProgress 表示幂等键已被占用但业务尚未完成。
	StatusInProgress = "in_progress"
	// StatusCompleted 表示业务已完成，记录可用于重放响应。
	StatusCompleted = "completed"

	// DefaultRetention 是已完成记录的最短保留期，覆盖客户端重试与人工补偿窗口。
	DefaultRetention = 7 * 24 * time.Hour
	// DefaultLease 是处理中记录的租约，进程异常退出后最长等待该时长即可重新占位。
	DefaultLease = time.Minute
	// DefaultCleanupInterval 是过期记录清理周期。
	DefaultCleanupInterval = time.Hour
	// DefaultCleanupBatch 是单次清理的最大记录数，避免长事务与锁放大。
	DefaultCleanupBatch = 500
	// maxScopeLength 与迁移文件的 scope 约束保持一致。
	maxScopeLength = 256
	// maxKeyLength 与迁移文件的幂等键约束保持一致。
	maxKeyLength = 128
)

var (
	// ErrInvalidRecord 表示幂等记录缺少必要字段或取值非法。
	ErrInvalidRecord = errors.New("幂等记录无效")
	// ErrLeaseLost 表示完成写回时记录已被其他请求接管或清理。
	ErrLeaseLost = errors.New("幂等记录租约已失效")
)

// Record 是一条幂等记录。response_* 字段仅在 completed 后有效。
type Record struct {
	ID                  string
	TenantID            string
	Scope               string
	Key                 string
	RequestHash         string
	Status              string
	ResponseStatus      int
	ResponseContentType string
	ResponseBody        []byte
	ExpiresAt           time.Time
}

// Store 抽象幂等记录的持久化。
type Store interface {
	// Claim 原子占位幂等键。成功占位返回 created=true；键已存在时返回原记录与 created=false。
	Claim(ctx context.Context, rec Record) (existing *Record, created bool, err error)
	// Complete 把处理中记录改写为完成并写入响应快照。
	Complete(ctx context.Context, id string, status int, contentType string, body []byte, expiresAt time.Time) error
	// Release 删除处理中记录，使失败请求可重试。
	Release(ctx context.Context, id string) error
	// DeleteExpired 批量删除已过期记录，返回删除条数。
	DeleteExpired(ctx context.Context, before time.Time, limit int) (int64, error)
}

const claimQuery = `INSERT INTO idempotency_keys
(id, tenant_id, scope, idempotency_key, request_hash, status, expires_at)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)
ON CONFLICT (tenant_id, scope, idempotency_key) DO NOTHING`

const findQuery = `SELECT id::text, tenant_id::text, scope, idempotency_key, request_hash, status,
response_status, response_content_type, response_body, expires_at
FROM idempotency_keys
WHERE tenant_id = $1::uuid AND scope = $2 AND idempotency_key = $3`

const deleteExpiredOneQuery = `DELETE FROM idempotency_keys WHERE id = $1::uuid AND expires_at <= $2`

const completeQuery = `UPDATE idempotency_keys
SET status = $2, response_status = $3, response_content_type = $4, response_body = $5,
    expires_at = $6, completed_at = now()
WHERE id = $1::uuid AND status = 'in_progress'`

const releaseQuery = `DELETE FROM idempotency_keys WHERE id = $1::uuid AND status = 'in_progress'`

const deleteExpiredQuery = `DELETE FROM idempotency_keys
WHERE id IN (
    SELECT id FROM idempotency_keys WHERE expires_at <= $1 ORDER BY expires_at LIMIT $2
)`

// PostgresStore 基于唯一 database/sql 连接池实现幂等存储。
type PostgresStore struct {
	db  *sql.DB
	now func() time.Time
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db, now: time.Now}
}

// Claim 先以 ON CONFLICT DO NOTHING 原子占位；冲突后读取原记录。
// 若原记录已过期，则先删除再重试一次占位，避免过期键永久阻塞。
func (s *PostgresStore) Claim(ctx context.Context, rec Record) (*Record, bool, error) {
	if err := validateClaim(rec); err != nil {
		return nil, false, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		result, err := s.db.ExecContext(ctx, claimQuery,
			rec.ID, rec.TenantID, rec.Scope, rec.Key, rec.RequestHash, rec.Status, rec.ExpiresAt)
		if err != nil {
			return nil, false, fmt.Errorf("占位幂等键失败: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return nil, false, fmt.Errorf("读取幂等占位结果失败: %w", err)
		}
		if affected == 1 {
			return nil, true, nil
		}

		existing, err := s.find(ctx, rec.TenantID, rec.Scope, rec.Key)
		if err != nil {
			return nil, false, err
		}
		if existing.ExpiresAt.After(s.now()) {
			return existing, false, nil
		}
		if _, err := s.db.ExecContext(ctx, deleteExpiredOneQuery, existing.ID, s.now()); err != nil {
			return nil, false, fmt.Errorf("删除过期幂等记录失败: %w", err)
		}
	}
	return nil, false, fmt.Errorf("%w: 幂等键并发占位失败", ErrLeaseLost)
}

// find 读取已存在的幂等记录。唯一索引保证查询到至多一条。
func (s *PostgresStore) find(ctx context.Context, tenantID, scope, key string) (*Record, error) {
	var (
		rec         Record
		respStatus  sql.NullInt64
		contentType sql.NullString
	)
	err := s.db.QueryRowContext(ctx, findQuery, tenantID, scope, key).Scan(
		&rec.ID, &rec.TenantID, &rec.Scope, &rec.Key, &rec.RequestHash, &rec.Status,
		&respStatus, &contentType, &rec.ResponseBody, &rec.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		// 占位冲突后记录又被清理，返回可重试错误，由调用方决定是否重新发起。
		return nil, fmt.Errorf("%w: 幂等记录已被清理", ErrLeaseLost)
	}
	if err != nil {
		return nil, fmt.Errorf("查询幂等记录失败: %w", err)
	}
	if respStatus.Valid {
		rec.ResponseStatus = int(respStatus.Int64)
	}
	if contentType.Valid {
		rec.ResponseContentType = contentType.String
	}
	return &rec, nil
}

// Complete 写回响应快照并延长保留期。租约已被接管时返回 ErrLeaseLost。
func (s *PostgresStore) Complete(ctx context.Context, id string, status int, contentType string, body []byte, expiresAt time.Time) error {
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 记录标识必须为 UUID", ErrInvalidRecord)
	}
	if status < 100 || status > 599 {
		return fmt.Errorf("%w: 响应状态码非法", ErrInvalidRecord)
	}
	result, err := s.db.ExecContext(ctx, completeQuery,
		id, StatusCompleted, status, contentType, body, expiresAt)
	if err != nil {
		return fmt.Errorf("写回幂等结果失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取幂等结果写回数量失败: %w", err)
	}
	if affected == 0 {
		return ErrLeaseLost
	}
	return nil
}

// Release 删除处理中记录。记录已完成或已被清理时视为成功。
func (s *PostgresStore) Release(ctx context.Context, id string) error {
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 记录标识必须为 UUID", ErrInvalidRecord)
	}
	if _, err := s.db.ExecContext(ctx, releaseQuery, id); err != nil {
		return fmt.Errorf("释放幂等记录失败: %w", err)
	}
	return nil
}

// DeleteExpired 删除 expires_at 不晚于 before 的记录，单批最多 limit 条。
func (s *PostgresStore) DeleteExpired(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = DefaultCleanupBatch
	}
	result, err := s.db.ExecContext(ctx, deleteExpiredQuery, before, limit)
	if err != nil {
		return 0, fmt.Errorf("清理过期幂等记录失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取清理数量失败: %w", err)
	}
	return affected, nil
}

func validateClaim(rec Record) error {
	if _, err := uuid.Parse(rec.ID); err != nil {
		return fmt.Errorf("%w: 记录标识必须为 UUID", ErrInvalidRecord)
	}
	if _, err := uuid.Parse(rec.TenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidRecord)
	}
	scope := strings.TrimSpace(rec.Scope)
	if scope == "" || len(scope) > maxScopeLength {
		return fmt.Errorf("%w: scope 必须为 1..%d 字节", ErrInvalidRecord, maxScopeLength)
	}
	if strings.TrimSpace(rec.Key) == "" || len(rec.Key) > maxKeyLength {
		return fmt.Errorf("%w: 幂等键必须为 1..%d 字节", ErrInvalidRecord, maxKeyLength)
	}
	if len(rec.RequestHash) != 64 {
		return fmt.Errorf("%w: 请求摘要必须为 64 位十六进制", ErrInvalidRecord)
	}
	if rec.Status != StatusInProgress {
		return fmt.Errorf("%w: 占位状态只能为 %s", ErrInvalidRecord, StatusInProgress)
	}
	if rec.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: 过期时间不能为空", ErrInvalidRecord)
	}
	return nil
}
