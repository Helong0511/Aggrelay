package event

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

const eventColumns = `id::text, tenant_id::text, event_type, event_version, source_system,
source_event_id, aggregate_type, aggregate_id, trace_id, correlation_id, payload,
event_status, attempts, available_at, locked_until, last_error, occurred_at, created_at, delivered_at`

const insertEventQuery = `INSERT INTO sys_event_outbox
(id, tenant_id, event_type, event_version, source_system, source_event_id,
 aggregate_type, aggregate_id, trace_id, correlation_id, payload, event_status, available_at, occurred_at)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, $14)
ON CONFLICT (tenant_id, source_system, source_event_id) DO NOTHING
RETURNING ` + eventColumns

const findEventQuery = `SELECT ` + eventColumns + `
FROM sys_event_outbox
WHERE tenant_id = $1::uuid AND id = $2::uuid`

const listEventSelectQuery = `SELECT ` + eventColumns + `
FROM sys_event_outbox
WHERE tenant_id = $1::uuid
AND ($2 = '' OR event_status = $2)`

const listEventQuery = listEventSelectQuery + `
ORDER BY created_at DESC, id DESC
LIMIT $3`

const listEventAfterQuery = listEventSelectQuery + `
AND (created_at, id) < ($3::timestamptz, $4::uuid)
ORDER BY created_at DESC, id DESC
LIMIT $5`

// claimEventQuery 用 SKIP LOCKED 领取可投递事件并设置租约，多 Worker 互不阻塞。
const claimEventQuery = `WITH claimed AS (
    SELECT id FROM sys_event_outbox
    WHERE available_at <= now()
      AND (
        event_status IN ('pending', 'failed')
        OR (event_status = 'delivering' AND locked_until IS NOT NULL AND locked_until <= now())
      )
    ORDER BY available_at ASC, created_at ASC
    FOR UPDATE SKIP LOCKED
    LIMIT $1
)
UPDATE sys_event_outbox o
SET event_status = 'delivering',
    attempts = o.attempts + 1,
    locked_until = now() + make_interval(secs => $2::double precision),
    last_error = ''
FROM claimed c
WHERE o.id = c.id
RETURNING o.` + "id::text, o.tenant_id::text, o.event_type, o.event_version, o.source_system, o.source_event_id, o.aggregate_type, o.aggregate_id, o.trace_id, o.correlation_id, o.payload, o.event_status, o.attempts, o.available_at, o.locked_until, o.last_error, o.occurred_at, o.created_at, o.delivered_at"

// Mark* 必须带 locked_until 租约 fencing：租约被其它 Worker 续领后旧 Worker 不得改写状态。
const markDeliveredQuery = `UPDATE sys_event_outbox
SET event_status = 'delivered', delivered_at = now(), locked_until = NULL, last_error = ''
WHERE id = $1::uuid AND event_status = 'delivering' AND locked_until = $2::timestamptz`

const markFailedQuery = `UPDATE sys_event_outbox
SET event_status = $2, available_at = $3, locked_until = NULL, last_error = $4
WHERE id = $1::uuid AND event_status = 'delivering' AND locked_until = $5::timestamptz`

const retryDeadQuery = `UPDATE sys_event_outbox
SET event_status = 'pending', attempts = 0, available_at = now(), locked_until = NULL, last_error = ''
WHERE tenant_id = $1::uuid AND id = $2::uuid AND event_status IN ('dead', 'failed')
RETURNING ` + eventColumns

const insertInboxQuery = `INSERT INTO sys_event_inbox
(id, tenant_id, consumer_name, event_id, source_system, event_type, event_version, payload, event_status)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::jsonb, 'received')
ON CONFLICT (tenant_id, consumer_name, event_id) DO NOTHING`

const purgeEventQuery = `DELETE FROM sys_event_outbox
WHERE id IN (
    SELECT id FROM sys_event_outbox
    WHERE event_status IN ('delivered', 'dead') AND created_at < $1
    LIMIT $2
)`

// PostgresStore 基于唯一 database/sql 连接池存取事件。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// AppendTx 在调用方事务内追加一条事件，业务写入与事件写入原子提交。
// 同一租户、来源系统与来源事件标识重复时返回 ErrConflict。
func AppendTx(ctx context.Context, tx *sql.Tx, e *Event) error {
	if tx == nil {
		return fmt.Errorf("%w: 事务不能为空", ErrInvalidArgument)
	}
	if err := New(e); err != nil {
		return err
	}
	created, err := scanEvent(tx.QueryRowContext(ctx, insertEventQuery,
		e.ID, e.TenantID, e.EventType, e.EventVersion, e.SourceSystem, e.SourceEventID,
		e.AggregateType, e.AggregateID, e.TraceID, e.CorrelationID,
		normalizePayload(e.Payload), e.Status, e.AvailableAt.UTC(), e.OccurredAt.UTC()))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return fmt.Errorf("写入事件失败: %w", err)
	}
	*e = *created
	return nil
}

// Append 在独立事务内追加一条事件；跨模块业务写入应使用 AppendTx。
func (s *PostgresStore) Append(ctx context.Context, e *Event) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事件事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := AppendTx(ctx, tx, e); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事件事务失败: %w", err)
	}
	return nil
}

// GetByTenantAndID 按租户与事件标识查询。
func (s *PostgresStore) GetByTenantAndID(ctx context.Context, tenantID, id string) (*Event, error) {
	if err := validateUUIDs(tenantID, id); err != nil {
		return nil, err
	}
	found, err := scanEvent(s.db.QueryRowContext(ctx, findEventQuery, tenantID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询事件失败: %w", err)
	}
	return found, nil
}

// ListOptions 描述事件列表的过滤与游标条件。
type ListOptions struct {
	Limit   int
	Status  string
	After   time.Time
	AfterID string
}

// ListByTenant 按租户列出事件，按创建时间倒序、标识倒序稳定排序。
// SQL 强制 WHERE tenant_id 过滤，跨租户事件不可见；limit 限定 1..MaxListLimit。
func (s *PostgresStore) ListByTenant(ctx context.Context, tenantID string, opts ListOptions) ([]*Event, error) {
	if _, err := uuid.Parse(strings.TrimSpace(tenantID)); err != nil {
		return nil, fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if opts.Limit < 1 || opts.Limit > MaxListLimit {
		return nil, fmt.Errorf("%w: 单页条数必须为 1..%d", ErrInvalidArgument, MaxListLimit)
	}
	status := strings.TrimSpace(opts.Status)
	if status != "" && !ValidStatus(status) {
		return nil, fmt.Errorf("%w: 状态取值不受支持", ErrInvalidArgument)
	}

	fetch := opts.Limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if opts.After.IsZero() {
		rows, err = s.db.QueryContext(ctx, listEventQuery, tenantID, status, fetch)
	} else {
		afterID := strings.TrimSpace(opts.AfterID)
		if _, parseErr := uuid.Parse(afterID); parseErr != nil {
			return nil, fmt.Errorf("%w: 游标事件标识必须为 UUID", ErrInvalidArgument)
		}
		rows, err = s.db.QueryContext(ctx, listEventAfterQuery, tenantID, status,
			opts.After.UTC(), afterID, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询事件列表失败: %w", err)
	}
	defer rows.Close()

	events := make([]*Event, 0, fetch)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描事件失败: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历事件列表失败: %w", err)
	}
	return events, nil
}

// RetryDead 把 dead 或 failed 事件重置为 pending，供人工重新投递。
// 事件不存在返回 ErrNotFound，状态不允许返回 ErrConflict。
func (s *PostgresStore) RetryDead(ctx context.Context, tenantID, id string) (*Event, error) {
	if err := validateUUIDs(tenantID, id); err != nil {
		return nil, err
	}
	updated, err := scanEvent(s.db.QueryRowContext(ctx, retryDeadQuery, tenantID, id))
	if errors.Is(err, sql.ErrNoRows) {
		if _, getErr := s.GetByTenantAndID(ctx, tenantID, id); getErr != nil {
			return nil, getErr
		}
		return nil, ErrConflict
	}
	if err != nil {
		return nil, fmt.Errorf("重试事件失败: %w", err)
	}
	return updated, nil
}

// ClaimBatch 领取至多 limit 条可投递事件并设置租约；无事件时返回空切片。
func (s *PostgresStore) ClaimBatch(ctx context.Context, limit int, lease time.Duration) ([]*Event, error) {
	if limit < 1 || limit > MaxListLimit {
		return nil, fmt.Errorf("%w: 领取条数必须为 1..%d", ErrInvalidArgument, MaxListLimit)
	}
	if lease < time.Second || lease > time.Hour {
		return nil, fmt.Errorf("%w: 租约必须在 1 秒到 1 小时之间", ErrInvalidArgument)
	}
	rows, err := s.db.QueryContext(ctx, claimEventQuery, limit, int64(lease/time.Second))
	if err != nil {
		return nil, fmt.Errorf("领取事件失败: %w", err)
	}
	defer rows.Close()

	events := make([]*Event, 0, limit)
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描领取事件失败: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历领取事件失败: %w", err)
	}
	return events, nil
}

// MarkDelivered 在投递成功后把事件置为 delivered。
// leaseUntil 必须与 ClaimBatch 返回的 LockedUntil 一致，否则返回 ErrConflict。
func (s *PostgresStore) MarkDelivered(ctx context.Context, id string, leaseUntil time.Time) error {
	if leaseUntil.IsZero() {
		return fmt.Errorf("%w: 租约截止时间不能为空", ErrInvalidArgument)
	}
	return s.mark(ctx, markDeliveredQuery, id, leaseUntil.UTC())
}

// MarkFailed 记录一次投递失败；dead 为 true 时进入死信，否则按 retryAt 退避重试。
// leaseUntil 必须与 ClaimBatch 返回的 LockedUntil 一致，否则返回 ErrConflict。
func (s *PostgresStore) MarkFailed(ctx context.Context, id, message string, retryAt, leaseUntil time.Time, dead bool) error {
	if leaseUntil.IsZero() {
		return fmt.Errorf("%w: 租约截止时间不能为空", ErrInvalidArgument)
	}
	status := StatusFailed
	if dead {
		status = StatusDead
	}
	return s.mark(ctx, markFailedQuery, id, status, retryAt.UTC(), truncateError(message), leaseUntil.UTC())
}

func (s *PostgresStore) mark(ctx context.Context, query, id string, args ...any) error {
	if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
		return fmt.Errorf("%w: 事件标识必须为 UUID", ErrInvalidArgument)
	}
	result, err := s.db.ExecContext(ctx, query, append([]any{id}, args...)...)
	if err != nil {
		return fmt.Errorf("更新事件状态失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取事件更新结果失败: %w", err)
	}
	if affected == 0 {
		return ErrConflict
	}
	return nil
}

// InsertInbox 持久化消费者入站事件；已存在同一 (consumer_name, event_id) 时返回 false。
func (s *PostgresStore) InsertInbox(ctx context.Context, e *InboxEvent) (bool, error) {
	if err := NewInbox(e); err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, insertInboxQuery,
		e.ID, e.TenantID, e.ConsumerName, e.EventID, e.SourceSystem,
		e.EventType, e.EventVersion, normalizePayload(e.Payload))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return false, nil
		}
		return false, fmt.Errorf("写入消费者入站事件失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("读取入站事件写入结果失败: %w", err)
	}
	return affected > 0, nil
}

// PurgeBefore 物理清理终态且早于 cutoff 的事件，单批最多 batch 条。
func (s *PostgresStore) PurgeBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	if batch < 1 || batch > 5000 {
		return 0, fmt.Errorf("%w: 单批清理条数必须为 1..5000", ErrInvalidArgument)
	}
	result, err := s.db.ExecContext(ctx, purgeEventQuery, cutoff.UTC(), batch)
	if err != nil {
		return 0, fmt.Errorf("清理过期事件失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取事件清理结果失败: %w", err)
	}
	return affected, nil
}

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的扫描能力。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanEvent(scanner rowScanner) (*Event, error) {
	var (
		e           Event
		lockedUntil sql.NullTime
		deliveredAt sql.NullTime
		payload     []byte
	)
	if err := scanner.Scan(&e.ID, &e.TenantID, &e.EventType, &e.EventVersion, &e.SourceSystem,
		&e.SourceEventID, &e.AggregateType, &e.AggregateID, &e.TraceID, &e.CorrelationID,
		&payload, &e.Status, &e.Attempts, &e.AvailableAt, &lockedUntil, &e.LastError,
		&e.OccurredAt, &e.CreatedAt, &deliveredAt); err != nil {
		return nil, err
	}
	e.Payload = payload
	if lockedUntil.Valid {
		value := lockedUntil.Time
		e.LockedUntil = &value
	}
	if deliveredAt.Valid {
		value := deliveredAt.Time
		e.DeliveredAt = &value
	}
	return &e, nil
}
