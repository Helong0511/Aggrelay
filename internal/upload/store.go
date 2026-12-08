// Package upload 提供服务端分片上传会话与分片记录的 PostgreSQL 存取。
// PostgreSQL 是分片状态的唯一权威，Redis 不参与正确性保障；
// 所有查询强制携带 tenant_id 与 uploader_user_id 过滤，跨租户与跨用户统一视为不存在。
package upload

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
	// StatusUploading 表示会话可接收分片。
	StatusUploading = "uploading"
	// StatusMerging 表示会话正在合并，禁止上传分片与取消。
	StatusMerging = "merging"
	// StatusCompleted 表示合并完成并已写入文件元数据。
	StatusCompleted = "completed"
	// StatusCanceled 表示会话被客户端取消。
	StatusCanceled = "canceled"
	// StatusExpired 表示会话超过有效期并被后台清理。
	StatusExpired = "expired"

	// DefaultCleanupBatch 是单批过期会话清理条数。
	DefaultCleanupBatch = 100
	// MaxCleanupBatch 是单批过期会话清理条数硬上限。
	MaxCleanupBatch = 1000
)

var (
	// ErrNotFound 表示会话不存在或属于其他租户/上传者。
	ErrNotFound = errors.New("上传会话不存在")
	// ErrStateConflict 表示会话状态不允许当前操作。
	ErrStateConflict = errors.New("上传会话状态冲突")
	// ErrExpired 表示会话已超过有效期。
	ErrExpired = errors.New("上传会话已过期")
	// ErrInvalidArgument 表示会话参数无效。
	ErrInvalidArgument = errors.New("上传会话参数无效")
)

// Session 是一条上传会话，对应 upload_sessions 表主要列。
type Session struct {
	ID              string
	TenantID        string
	UploaderUserID  string
	FileName        string
	ContentType     string
	SizeBytes       int64
	ChunkSize       int64
	ChunkCount      int
	ExpectedSHA256  string
	Status          string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ExpiresAt       time.Time
	CompletedFileID string
}

// Part 是一条已上传分片记录。
type Part struct {
	UploadID  string
	PartIndex int
	SizeBytes int64
	SHA256    string
	CreatedAt time.Time
}

// ExpiredSession 是待清理的过期会话标识。
type ExpiredSession struct {
	TenantID string
	ID       string
	Status   string
}

// Store 抽象分片上传会话的持久化。
type Store interface {
	Create(ctx context.Context, s *Session) error
	Get(ctx context.Context, tenantID, uploaderUserID, uploadID string) (*Session, error)
	ListParts(ctx context.Context, tenantID, uploadID string) ([]*Part, error)
	AddPart(ctx context.Context, tenantID, uploadID string, index int, size int64, sha256 string) (created bool, existingSHA256 string, err error)
	DeletePart(ctx context.Context, tenantID, uploadID string, index int, sha256 string) error
	BeginMerge(ctx context.Context, tenantID, uploaderUserID, uploadID string) (*Session, error)
	AbortMerge(ctx context.Context, tenantID, uploaderUserID, uploadID string) error
	MarkCompleted(ctx context.Context, tenantID, uploaderUserID, uploadID, fileID string) error
	Cancel(ctx context.Context, tenantID, uploaderUserID, uploadID string) error
	ListExpired(ctx context.Context, before time.Time, limit int) ([]*ExpiredSession, error)
	// MarkExpired 尝试抢占过期会话；claimed=true 表示本调用成功转为 expired。
	// 已是 expired 的会话可由清理任务继续幂等删除分片。
	MarkExpired(ctx context.Context, tenantID, uploadID string) (claimed bool, err error)
}

const insertSessionQuery = `INSERT INTO upload_sessions
(id, tenant_id, uploader_user_id, file_name, content_type, size_bytes, chunk_size, chunk_count,
 expected_sha256, status, expires_at)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, NULLIF($9, ''), 'uploading', $10)`

const findSessionQuery = `SELECT id::text, tenant_id::text, uploader_user_id::text, file_name,
content_type, size_bytes, chunk_size, chunk_count, COALESCE(expected_sha256, ''),
status, created_at, updated_at, expires_at, COALESCE(completed_file_id::text, '')
FROM upload_sessions
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND id = $3::uuid`

const listPartsQuery = `SELECT p.upload_id::text, p.part_index, p.size_bytes, p.sha256, p.created_at
FROM upload_parts p
JOIN upload_sessions s ON s.id = p.upload_id
WHERE p.upload_id = $1::uuid AND s.tenant_id = $2::uuid
ORDER BY p.part_index`

// 仅 uploading 且未过期的会话可登记新分片，避免与过期清理竞态写入脏分片。
const addPartQuery = `INSERT INTO upload_parts (upload_id, part_index, size_bytes, sha256)
SELECT $1::uuid, $2, $3, $4
WHERE EXISTS (
    SELECT 1 FROM upload_sessions
    WHERE id = $1::uuid AND tenant_id = $5::uuid
      AND status = 'uploading' AND expires_at > now()
)
ON CONFLICT (upload_id, part_index) DO NOTHING`

const findSessionStatusQuery = `SELECT status, expires_at > now()
FROM upload_sessions
WHERE id = $1::uuid AND tenant_id = $2::uuid`

const findPartQuery = `SELECT p.sha256
FROM upload_parts p
JOIN upload_sessions s ON s.id = p.upload_id
WHERE p.upload_id = $1::uuid AND p.part_index = $2 AND s.tenant_id = $3::uuid`

const deletePartQuery = `DELETE FROM upload_parts p
WHERE p.upload_id = $1::uuid AND p.part_index = $2 AND p.sha256 = $3
AND EXISTS (SELECT 1 FROM upload_sessions s WHERE s.id = p.upload_id AND s.tenant_id = $4::uuid)`

const beginMergeQuery = `UPDATE upload_sessions SET status = 'merging', updated_at = now()
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND id = $3::uuid AND status = 'uploading'`

const abortMergeQuery = `UPDATE upload_sessions SET status = 'uploading', updated_at = now()
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND id = $3::uuid AND status = 'merging'`

const completeSessionQuery = `UPDATE upload_sessions
SET status = 'completed', completed_file_id = $4::uuid, updated_at = now()
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND id = $3::uuid AND status = 'merging'`

const cancelSessionQuery = `UPDATE upload_sessions SET status = 'canceled', updated_at = now()
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND id = $3::uuid AND status = 'uploading'`

// 仅清理 uploading：merging 会话可能正在读分片，不可与清理并发删盘。
const listExpiredQuery = `SELECT tenant_id::text, id::text, status
FROM upload_sessions
WHERE expires_at <= $1 AND status IN ('uploading', 'expired')
ORDER BY expires_at ASC
LIMIT $2`

const markExpiredQuery = `UPDATE upload_sessions SET status = 'expired', updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'uploading'
  AND expires_at <= now()`

// PostgresStore 基于唯一 database/sql 连接池存取上传会话。
type PostgresStore struct {
	db  *sql.DB
	now func() time.Time
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db, now: time.Now}
}

// Create 写入一条新的 uploading 会话。
func (s *PostgresStore) Create(ctx context.Context, session *Session) error {
	if err := validateSession(session); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, insertSessionQuery,
		session.ID, session.TenantID, session.UploaderUserID, session.FileName, session.ContentType,
		session.SizeBytes, session.ChunkSize, session.ChunkCount, session.ExpectedSHA256, session.ExpiresAt)
	if err != nil {
		return fmt.Errorf("写入上传会话失败: %w", err)
	}
	return nil
}

// Get 按租户、上传者与会话标识查询会话。
func (s *PostgresStore) Get(ctx context.Context, tenantID, uploaderUserID, uploadID string) (*Session, error) {
	if err := validateOwners(tenantID, uploaderUserID, uploadID); err != nil {
		return nil, err
	}
	row := s.db.QueryRowContext(ctx, findSessionQuery, tenantID, uploaderUserID, uploadID)
	session, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询上传会话失败: %w", err)
	}
	return session, nil
}

// ListParts 按分片编号升序列出会话已上传分片。
func (s *PostgresStore) ListParts(ctx context.Context, tenantID, uploadID string) ([]*Part, error) {
	if err := validateOwners(tenantID, "", uploadID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, listPartsQuery, uploadID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("查询分片记录失败: %w", err)
	}
	defer rows.Close()

	parts := make([]*Part, 0, 8)
	for rows.Next() {
		var p Part
		if err := rows.Scan(&p.UploadID, &p.PartIndex, &p.SizeBytes, &p.SHA256, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("扫描分片记录失败: %w", err)
		}
		parts = append(parts, &p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历分片记录失败: %w", err)
	}
	return parts, nil
}

// AddPart 以唯一约束原子登记分片。已存在时返回 created=false 与既有分片摘要，
// 便于调用方对同片同摘要做幂等成功、不同摘要返回冲突。
func (s *PostgresStore) AddPart(ctx context.Context, tenantID, uploadID string,
	index int, size int64, sha256 string) (bool, string, error) {
	if err := validateOwners(tenantID, "", uploadID); err != nil {
		return false, "", err
	}
	if index < 0 {
		return false, "", fmt.Errorf("%w: 分片编号不能为负数", ErrInvalidArgument)
	}
	digest, err := normalizeSHA256(sha256)
	if err != nil {
		return false, "", err
	}
	if size < 1 {
		return false, "", fmt.Errorf("%w: 分片大小必须为正数", ErrInvalidArgument)
	}

	result, err := s.db.ExecContext(ctx, addPartQuery, uploadID, index, size, digest, tenantID)
	if err != nil {
		return false, "", fmt.Errorf("登记分片失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, "", fmt.Errorf("读取分片登记结果失败: %w", err)
	}
	if affected == 1 {
		return true, "", nil
	}

	var existing string
	err = s.db.QueryRowContext(ctx, findPartQuery, uploadID, index, tenantID).Scan(&existing)
	if err == nil {
		return false, existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, "", fmt.Errorf("查询既有分片失败: %w", err)
	}
	// 无既有分片：区分会话不存在 / 过期 / 状态冲突，供 PutPart 与清理竞态验收。
	var status string
	var stillValid bool
	err = s.db.QueryRowContext(ctx, findSessionStatusQuery, uploadID, tenantID).Scan(&status, &stillValid)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", ErrNotFound
	}
	if err != nil {
		return false, "", fmt.Errorf("查询上传会话状态失败: %w", err)
	}
	if status == StatusExpired || !stillValid {
		return false, "", ErrExpired
	}
	if status != StatusUploading {
		return false, "", ErrStateConflict
	}
	return false, "", ErrNotFound
}

// DeletePart 删除仍持有指定摘要的分片记录，用于登记成功但落盘失败的补偿。
func (s *PostgresStore) DeletePart(ctx context.Context, tenantID, uploadID string, index int, sha256 string) error {
	if err := validateOwners(tenantID, "", uploadID); err != nil {
		return err
	}
	digest, err := normalizeSHA256(sha256)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, deletePartQuery, uploadID, index, digest, tenantID); err != nil {
		return fmt.Errorf("删除分片记录失败: %w", err)
	}
	return nil
}

// BeginMerge 在事务中对会话行加锁并原子地把 uploading 转为 merging。
// 事务只覆盖状态校验与转换，不覆盖流式合并，避免长时间持有行锁。
func (s *PostgresStore) BeginMerge(ctx context.Context, tenantID, uploaderUserID, uploadID string) (*Session, error) {
	if err := validateOwners(tenantID, uploaderUserID, uploadID); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启合并事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, findSessionQuery+" FOR UPDATE", tenantID, uploaderUserID, uploadID)
	session, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("锁定上传会话失败: %w", err)
	}
	if session.Status != StatusUploading {
		if session.Status == StatusExpired || !session.ExpiresAt.After(s.now()) {
			return nil, ErrExpired
		}
		return nil, ErrStateConflict
	}
	if !session.ExpiresAt.After(s.now()) {
		return nil, ErrExpired
	}
	result, err := tx.ExecContext(ctx, beginMergeQuery, tenantID, uploaderUserID, uploadID)
	if err != nil {
		return nil, fmt.Errorf("切换合并状态失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("读取合并状态切换结果失败: %w", err)
	}
	if affected == 0 {
		return nil, ErrStateConflict
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交合并状态失败: %w", err)
	}
	session.Status = StatusMerging
	return session, nil
}

// AbortMerge 把 merging 回退为 uploading，允许客户端修复后重试合并。
func (s *PostgresStore) AbortMerge(ctx context.Context, tenantID, uploaderUserID, uploadID string) error {
	if err := validateOwners(tenantID, uploaderUserID, uploadID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, abortMergeQuery, tenantID, uploaderUserID, uploadID); err != nil {
		return fmt.Errorf("回退合并状态失败: %w", err)
	}
	return nil
}

// MarkCompleted 把 merging 会话标记为完成并记录最终文件标识。
func (s *PostgresStore) MarkCompleted(ctx context.Context, tenantID, uploaderUserID, uploadID, fileID string) error {
	if err := validateOwners(tenantID, uploaderUserID, uploadID); err != nil {
		return err
	}
	if _, err := uuid.Parse(fileID); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	result, err := s.db.ExecContext(ctx, completeSessionQuery, tenantID, uploaderUserID, uploadID, fileID)
	if err != nil {
		return fmt.Errorf("标记会话完成失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取会话完成标记结果失败: %w", err)
	}
	if affected == 0 {
		return ErrStateConflict
	}
	return nil
}

// Cancel 把 uploading 会话标记为 canceled。状态不符时返回 ErrStateConflict。
func (s *PostgresStore) Cancel(ctx context.Context, tenantID, uploaderUserID, uploadID string) error {
	if err := validateOwners(tenantID, uploaderUserID, uploadID); err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, cancelSessionQuery, tenantID, uploaderUserID, uploadID)
	if err != nil {
		return fmt.Errorf("取消上传会话失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取取消结果失败: %w", err)
	}
	if affected == 0 {
		return ErrStateConflict
	}
	return nil
}

// ListExpired 返回 expires_at 不晚于 before 的 uploading/expired 会话，供后台清理与删盘重试。
func (s *PostgresStore) ListExpired(ctx context.Context, before time.Time, limit int) ([]*ExpiredSession, error) {
	if before.IsZero() {
		return nil, fmt.Errorf("%w: 过期截止时间不能为空", ErrInvalidArgument)
	}
	if limit < 1 || limit > MaxCleanupBatch {
		return nil, fmt.Errorf("%w: 单批条数必须为 1..%d", ErrInvalidArgument, MaxCleanupBatch)
	}
	rows, err := s.db.QueryContext(ctx, listExpiredQuery, before.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("查询过期上传会话失败: %w", err)
	}
	defer rows.Close()

	sessions := make([]*ExpiredSession, 0, limit)
	for rows.Next() {
		var e ExpiredSession
		if err := rows.Scan(&e.TenantID, &e.ID, &e.Status); err != nil {
			return nil, fmt.Errorf("扫描过期上传会话失败: %w", err)
		}
		sessions = append(sessions, &e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历过期上传会话失败: %w", err)
	}
	return sessions, nil
}

// MarkExpired 原子地把已到期且仍处于 uploading 的会话标记为 expired。
// claimed=false 表示会话已不在 uploading（例如已进入 merging 或已被其它清理抢占），调用方不得删分片。
func (s *PostgresStore) MarkExpired(ctx context.Context, tenantID, uploadID string) (bool, error) {
	if err := validateOwners(tenantID, "", uploadID); err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, markExpiredQuery, tenantID, uploadID)
	if err != nil {
		return false, fmt.Errorf("标记会话过期失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("读取会话过期标记结果失败: %w", err)
	}
	return affected > 0, nil
}

// rowScanner 抽象 QueryRow 与事务内 QueryRow 的共同能力。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanSession(row rowScanner) (*Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.TenantID, &s.UploaderUserID, &s.FileName, &s.ContentType,
		&s.SizeBytes, &s.ChunkSize, &s.ChunkCount, &s.ExpectedSHA256, &s.Status,
		&s.CreatedAt, &s.UpdatedAt, &s.ExpiresAt, &s.CompletedFileID)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func validateOwners(tenantID, uploaderUserID, uploadID string) error {
	if _, err := uuid.Parse(strings.TrimSpace(tenantID)); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if uploaderUserID != "" {
		if _, err := uuid.Parse(strings.TrimSpace(uploaderUserID)); err != nil {
			return fmt.Errorf("%w: 上传者标识必须为 UUID", ErrInvalidArgument)
		}
	}
	if _, err := uuid.Parse(strings.TrimSpace(uploadID)); err != nil {
		return fmt.Errorf("%w: 会话标识必须为 UUID", ErrInvalidArgument)
	}
	return nil
}

func validateSession(s *Session) error {
	if s == nil {
		return ErrInvalidArgument
	}
	if err := validateOwners(s.TenantID, s.UploaderUserID, s.ID); err != nil {
		return err
	}
	if strings.TrimSpace(s.FileName) == "" || strings.TrimSpace(s.ContentType) == "" {
		return ErrInvalidArgument
	}
	if s.SizeBytes < 1 || s.ChunkSize < 1 || s.ChunkCount < 1 {
		return fmt.Errorf("%w: 大小与分片数必须为正数", ErrInvalidArgument)
	}
	if s.ExpectedSHA256 != "" {
		if _, err := normalizeSHA256(s.ExpectedSHA256); err != nil {
			return err
		}
	}
	if s.Status != "" && s.Status != StatusUploading {
		return fmt.Errorf("%w: 新建会话状态只能为 %s", ErrInvalidArgument, StatusUploading)
	}
	if s.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: 会话过期时间不能为空", ErrInvalidArgument)
	}
	return nil
}

// normalizeSHA256 校验并归一化内容摘要：去空白、转小写，必须为 64 位十六进制。
func normalizeSHA256(raw string) (string, error) {
	digest := strings.ToLower(strings.TrimSpace(raw))
	if len(digest) != 64 {
		return "", fmt.Errorf("%w: 内容摘要必须为 64 位十六进制", ErrInvalidArgument)
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", fmt.Errorf("%w: 内容摘要必须为 64 位十六进制", ErrInvalidArgument)
		}
	}
	return digest, nil
}
