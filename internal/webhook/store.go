package webhook

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/event"
)

const (
	maxPayloadBytes = 256 << 10
	// DefaultRetention 是 Webhook 入站去重记录的默认保留时长，
	// 必须覆盖供应商最大重试期与业务补偿窗口。
	DefaultRetention = 30 * 24 * time.Hour
	// DefaultCleanupInterval 是过期入站记录清理任务的默认运行间隔。
	DefaultCleanupInterval = time.Hour
	// DefaultPurgeBatch 是单批物理清理条数。
	DefaultPurgeBatch = 500
)

const insertInboundQuery = `INSERT INTO sys_webhook_inbox
(id, tenant_id, provider, external_event_id, event_type, event_version, nonce, payload)
VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8::jsonb)
ON CONFLICT (tenant_id, provider, external_event_id) DO NOTHING`

const purgeInboundQuery = `DELETE FROM sys_webhook_inbox
WHERE id IN (
    SELECT id FROM sys_webhook_inbox
    WHERE received_at < $1
    LIMIT $2
)`

// Inbound 是一条已通过签名校验的外部回调记录，不含签名与密钥。
type Inbound struct {
	ID              string
	TenantID        string
	Provider        string
	ExternalEventID string
	EventType       string
	EventVersion    int
	Nonce           string
	Payload         json.RawMessage
	ReceivedAt      time.Time
}

// PostgresStore 基于唯一 database/sql 连接池存取 Webhook 入站记录。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// Record 在单个事务内写入入站记录并追加对应的 Outbox 事件。
// 同一 (tenant_id, provider, external_event_id) 已存在时返回 false，表示重复回调。
func (s *PostgresStore) Record(ctx context.Context, in *Inbound, outbox *event.Event) (bool, error) {
	if err := validateInbound(in); err != nil {
		return false, err
	}
	if outbox == nil {
		return false, fmt.Errorf("%w: 待追加事件不能为空", ErrInvalidRequest)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("开启回调事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, insertInboundQuery,
		in.ID, in.TenantID, in.Provider, in.ExternalEventID,
		in.EventType, in.EventVersion, in.Nonce, in.Payload)
	if err != nil {
		return false, fmt.Errorf("写入回调入站记录失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("读取回调入站写入结果失败: %w", err)
	}
	if affected == 0 {
		return false, nil
	}

	if err := event.AppendTx(ctx, tx, outbox); err != nil {
		if errors.Is(err, event.ErrConflict) {
			// 入站记录曾被清理但 Outbox 事件仍在，按重复回调处理。
			return false, nil
		}
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交回调事务失败: %w", err)
	}
	return true, nil
}

// PurgeBefore 物理清理早于 cutoff 的入站记录，单批最多 batch 条。
func (s *PostgresStore) PurgeBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	if batch < 1 || batch > 5000 {
		return 0, fmt.Errorf("%w: 单批清理条数必须为 1..5000", ErrInvalidRequest)
	}
	result, err := s.db.ExecContext(ctx, purgeInboundQuery, cutoff.UTC(), batch)
	if err != nil {
		return 0, fmt.Errorf("清理过期回调记录失败: %w", err)
	}
	return result.RowsAffected()
}

// RunCleanup 周期性清理超过保留期的回调入站记录。
func RunCleanup(ctx context.Context, store *PostgresStore, interval, retention time.Duration, batch int) {
	if store == nil || interval <= 0 || retention <= 0 || batch <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		purgeOnce(ctx, store, retention, batch)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func purgeOnce(ctx context.Context, store *PostgresStore, retention time.Duration, batch int) {
	removed, err := store.PurgeBefore(ctx, time.Now().UTC().Add(-retention), batch)
	if err != nil {
		logx.Errorf("清理过期回调记录失败: %v", err)
		return
	}
	if removed > 0 {
		logx.Infof("已清理 %d 条过期回调记录", removed)
	}
}

func validateInbound(in *Inbound) error {
	if in == nil {
		return ErrInvalidRequest
	}
	if strings.TrimSpace(in.ID) == "" {
		in.ID = uuid.NewString()
	}
	if in.ReceivedAt.IsZero() {
		in.ReceivedAt = time.Now().UTC()
	}
	if len(in.Payload) == 0 {
		in.Payload = json.RawMessage("{}")
	}
	if _, err := uuid.Parse(strings.TrimSpace(in.ID)); err != nil {
		return fmt.Errorf("%w: 入站记录标识必须为 UUID", ErrInvalidRequest)
	}
	if _, err := uuid.Parse(strings.TrimSpace(in.TenantID)); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidRequest)
	}
	if !validToken(in.Provider, 1, 64) {
		return fmt.Errorf("%w: provider 必须为 1..64 字节的小写字母、数字、点、下划线或连字符", ErrInvalidRequest)
	}
	if !validText(in.ExternalEventID, 1, 200) {
		return fmt.Errorf("%w: 外部事件标识必须为 1..200 字节", ErrInvalidRequest)
	}
	if !validToken(in.EventType, 1, 128) {
		return fmt.Errorf("%w: 事件类型非法", ErrInvalidRequest)
	}
	if in.EventVersion < 1 || in.EventVersion > 1000 {
		return fmt.Errorf("%w: 事件版本必须在 1..1000 之间", ErrInvalidRequest)
	}
	if !validVisible(in.Nonce, 8, 128) {
		return fmt.Errorf("%w: nonce 必须为 8..128 个可见 ASCII 字符", ErrInvalidRequest)
	}
	if len(in.Payload) > maxPayloadBytes || !json.Valid(in.Payload) {
		return fmt.Errorf("%w: payload 必须为不超过 %d 字节的合法 JSON", ErrInvalidRequest, maxPayloadBytes)
	}
	return nil
}
