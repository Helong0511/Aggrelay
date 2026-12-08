// Package filemeta 提供文件元数据的 PostgreSQL 存取。
// 二进制内容不入库，元数据查询强制携带 tenant_id 实现租户隔离。
package filemeta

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

// StatusActive 是新上传文件的唯一初始状态。
const StatusActive = "active"

// StatusDeleted 表示文件已逻辑删除，不再出现在列表、秒传与下载中。
const StatusDeleted = "deleted"

var (
	// ErrNotFound 表示文件不存在；调用方不得据此区分租户或文件标识。
	ErrNotFound = errors.New("文件不存在")
	// ErrInvalidArgument 表示元数据参数无效。
	ErrInvalidArgument = errors.New("文件元数据参数无效")
	// ErrConflict 表示对象键或文件标识已存在。
	ErrConflict = errors.New("文件元数据已存在")
	// ErrObjectMissing 表示元数据仍在但磁盘对象已不存在，无法恢复。
	ErrObjectMissing = errors.New("文件对象缺失")
)

// FileMeta 是一条文件元数据，对应 files 表全部列。
type FileMeta struct {
	ID             string
	TenantID       string
	UploaderUserID string
	FileName       string
	ObjectKey      string
	SHA256         string
	SizeBytes      int64
	ContentType    string
	Status         string
	CreatedAt      time.Time
}

const insertQuery = `INSERT INTO files
(id, tenant_id, uploader_user_id, file_name, object_key, sha256, size_bytes, content_type, status)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9)`

const findQuery = `SELECT id::text, tenant_id::text, uploader_user_id::text, file_name, object_key,
sha256, size_bytes, content_type, status, created_at
FROM files
WHERE tenant_id = $1::uuid AND id = $2::uuid`

// MaxListLimit 是分页列表单页条数硬上限。
const MaxListLimit = 100

// findHashQuery 用于同一租户同一上传者范围内的内容摘要查询（秒传）。
// 强制 tenant_id 与 uploader_user_id 过滤，跨租户或跨用户均视为不存在。
const findHashQuery = `SELECT id::text, tenant_id::text, uploader_user_id::text, file_name, object_key,
sha256, size_bytes, content_type, status, created_at
FROM files
WHERE tenant_id = $1::uuid AND uploader_user_id = $2::uuid AND sha256 = $3 AND status = 'active'
ORDER BY created_at DESC LIMIT 1`

// listSelectQuery 是列表查询的公共前缀，强制租户过滤并按状态过滤（空值默认 active），
// 并按展示文件名做大小写不敏感的字母子串过滤（POSITION 按字面匹配，无需转义通配符）。
const listSelectQuery = `SELECT id::text, tenant_id::text, uploader_user_id::text, file_name, object_key,
sha256, size_bytes, content_type, status, created_at
FROM files
WHERE tenant_id = $1::uuid
AND status = COALESCE(NULLIF($2::text, ''), 'active')
AND ($3::text = '' OR POSITION(lower($3::text) IN lower(file_name)) > 0)`

// listQuery 是无游标时的首屏查询。
const listQuery = listSelectQuery + `
ORDER BY created_at DESC, id DESC
LIMIT $4`

// listAfterQuery 使用 (created_at, id) 行值比较实现键集游标分页，
// 与 ORDER BY created_at DESC, id DESC 的稳定排序一致。
const listAfterQuery = listSelectQuery + `
AND (created_at, id) < ($4::timestamptz, $5::uuid)
ORDER BY created_at DESC, id DESC
LIMIT $6`

// markDeletedQuery 将 active 文件逻辑删除并记录删除时间；重复删除影响行数为 0。
const markDeletedQuery = `UPDATE files SET status = 'deleted', deleted_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'active'`

// listPurgeCandidatesQuery 选出超过保留期的逻辑删除文件，供后台任务物理清理。
// 只返回标识与对象键，不返回展示字段，避免清理路径接触业务内容。
const listPurgeCandidatesQuery = `SELECT id::text, tenant_id::text, object_key
FROM files
WHERE status = 'deleted' AND deleted_at IS NOT NULL AND deleted_at < $1
ORDER BY deleted_at ASC
LIMIT $2`

// deletePurgedQuery 物理删除已逻辑删除的元数据；保留 tenant_id 过滤作为纵深防御。
const deletePurgedQuery = `DELETE FROM files
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'deleted'`

// listObjectKeysQuery 按对象键字典序做 keyset 分页，供磁盘与元数据对账。
const listObjectKeysQuery = `SELECT object_key FROM files
WHERE object_key > $1
ORDER BY object_key
LIMIT $2`

// existsObjectKeyQuery 判断对象键是否仍被任何元数据引用。
const existsObjectKeyQuery = `SELECT 1 FROM files WHERE object_key = $1 LIMIT 1`

const (
	// DefaultObjectKeyBatch 是对象键对账单批条数。
	DefaultObjectKeyBatch = 500
	// MaxObjectKeyBatch 是对象键对账单批硬上限。
	MaxObjectKeyBatch = 1000
)

// restoreQuery 把逻辑删除的文件恢复为 active 并清除删除时间；非 deleted 状态影响行数为 0。
const restoreQuery = `UPDATE files SET status = 'active', deleted_at = NULL
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'deleted'`

// PurgedFile 是待物理清理文件的标识与对象键。
type PurgedFile struct {
	ID        string
	TenantID  string
	ObjectKey string
}

const (
	// DefaultPurgeBatch 是单批物理清理候选条数。
	DefaultPurgeBatch = 100
	// MaxPurgeBatch 是单批物理清理条数硬上限。
	MaxPurgeBatch = 1000
)

// PostgresStore 基于唯一 database/sql 连接池存取文件元数据。
type PostgresStore struct {
	db *sql.DB
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// Insert 写入一条新文件元数据，状态必须为 active。
func (s *PostgresStore) Insert(ctx context.Context, m *FileMeta) error {
	if err := validateInsert(m); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, insertQuery,
		m.ID, m.TenantID, m.UploaderUserID, m.FileName, m.ObjectKey,
		m.SHA256, m.SizeBytes, m.ContentType, m.Status)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return fmt.Errorf("写入文件元数据失败: %w", err)
	}
	return nil
}

// GetByTenantAndID 按租户与文件标识查询元数据。
// SQL 强制 WHERE tenant_id 与 id 同时过滤，跨租户访问等同于文件不存在。
func (s *PostgresStore) GetByTenantAndID(ctx context.Context, tenantID, id string) (*FileMeta, error) {
	if _, err := uuid.Parse(strings.TrimSpace(tenantID)); err != nil {
		return nil, fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
		return nil, fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	var m FileMeta
	err := s.db.QueryRowContext(ctx, findQuery, tenantID, id).Scan(
		&m.ID, &m.TenantID, &m.UploaderUserID, &m.FileName, &m.ObjectKey,
		&m.SHA256, &m.SizeBytes, &m.ContentType, &m.Status, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询文件元数据失败: %w", err)
	}
	return &m, nil
}

// GetByTenantUploaderAndHash 按租户、上传者与内容摘要查询最新一条 active 元数据。
// 仅允许同一租户且同一上传者复用已有文件，跨用户去重不开放，避免越权引用他人文件。
func (s *PostgresStore) GetByTenantUploaderAndHash(ctx context.Context,
	tenantID, uploaderUserID, sha256 string) (*FileMeta, error) {
	tenantID = strings.TrimSpace(tenantID)
	uploaderUserID = strings.TrimSpace(uploaderUserID)
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(uploaderUserID); err != nil {
		return nil, fmt.Errorf("%w: 上传者标识必须为 UUID", ErrInvalidArgument)
	}
	digest, err := NormalizeSHA256(sha256)
	if err != nil {
		return nil, err
	}
	var m FileMeta
	err = s.db.QueryRowContext(ctx, findHashQuery, tenantID, uploaderUserID, digest).Scan(
		&m.ID, &m.TenantID, &m.UploaderUserID, &m.FileName, &m.ObjectKey,
		&m.SHA256, &m.SizeBytes, &m.ContentType, &m.Status, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("按摘要查询文件元数据失败: %w", err)
	}
	return &m, nil
}

// MarkDeleted 将租户内的 active 文件逻辑删除。
// 影响行数为 0 表示文件不存在、属于其他租户或已删除，统一返回 ErrNotFound 避免存在性探测。
func (s *PostgresStore) MarkDeleted(ctx context.Context, tenantID, id string) error {
	tenantID = strings.TrimSpace(tenantID)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(tenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	result, err := s.db.ExecContext(ctx, markDeletedQuery, tenantID, id)
	if err != nil {
		return fmt.Errorf("删除文件元数据失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取删除影响行数失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// 列表状态过滤取值：active 正常文件，deleted 回收站文件。
const (
	ListStatusActive  = "active"
	ListStatusDeleted = "deleted"
)

// ListOptions 描述列表查询的过滤与游标条件。
// Limit 为请求单页条数，存储层会多取一条供调用方判断是否还有下一页。
type ListOptions struct {
	Limit    int
	FileName string    // 非空时按展示文件名做大小写不敏感的子串过滤
	Status   string    // active 或 deleted；为空时默认 active
	After    time.Time // 非零时只返回排序位置在该时间与标识之后的记录
	AfterID  string    // 与 After 配对的文件标识，必须是合法 UUID
}

// ListByTenant 按租户列出文件元数据，按创建时间倒序、文件标识倒序稳定排序。
// SQL 强制 WHERE tenant_id 过滤，跨租户文件不可见；limit 限定 1..MaxListLimit；
// Status 仅支持 active（默认）与 deleted；非空 FileName 按字面子串过滤；
// 游标必须同时提供 After 与 AfterID。
func (s *PostgresStore) ListByTenant(ctx context.Context, tenantID string, opts ListOptions) ([]*FileMeta, error) {
	tenantID = strings.TrimSpace(tenantID)
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if opts.Limit < 1 || opts.Limit > MaxListLimit {
		return nil, fmt.Errorf("%w: 单页条数必须为 1..%d", ErrInvalidArgument, MaxListLimit)
	}
	fileName := strings.TrimSpace(opts.FileName)
	if len(fileName) > 255 || !utf8.ValidString(fileName) {
		return nil, fmt.Errorf("%w: 文件名过滤必须为不超过 255 字节的合法 UTF-8", ErrInvalidArgument)
	}
	status := strings.TrimSpace(opts.Status)
	if status != "" && status != ListStatusActive && status != ListStatusDeleted {
		return nil, fmt.Errorf("%w: 状态过滤仅支持 active 或 deleted", ErrInvalidArgument)
	}

	fetch := opts.Limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if opts.After.IsZero() {
		rows, err = s.db.QueryContext(ctx, listQuery, tenantID, status, fileName, fetch)
	} else {
		afterID := strings.TrimSpace(opts.AfterID)
		if _, parseErr := uuid.Parse(afterID); parseErr != nil {
			return nil, fmt.Errorf("%w: 游标文件标识必须为 UUID", ErrInvalidArgument)
		}
		rows, err = s.db.QueryContext(ctx, listAfterQuery, tenantID, status, fileName,
			opts.After.UTC(), afterID, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询文件列表失败: %w", err)
	}
	defer rows.Close()

	metas := make([]*FileMeta, 0, fetch)
	for rows.Next() {
		var m FileMeta
		if err := rows.Scan(&m.ID, &m.TenantID, &m.UploaderUserID, &m.FileName, &m.ObjectKey,
			&m.SHA256, &m.SizeBytes, &m.ContentType, &m.Status, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("扫描文件元数据失败: %w", err)
		}
		metas = append(metas, &m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历文件列表失败: %w", err)
	}
	return metas, nil
}

// Restore 将租户内的 deleted 文件恢复为 active。
// objectCheck 若提供，则在文件级 advisory lock 内先校验对象仍在，再改状态，
// 与物理清理互斥，避免「active 但对象已删」。
// 影响行数为 0 表示记录不存在、属于其他租户或已不是 deleted 状态，统一返回 ErrNotFound。
func (s *PostgresStore) Restore(ctx context.Context, tenantID, id string, objectCheck ...func(objectKey string) error) error {
	tenantID = strings.TrimSpace(tenantID)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(tenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	var check func(string) error
	if len(objectCheck) > 0 {
		check = objectCheck[0]
	}
	if check == nil {
		return execAffected(ctx, s.db, restoreQuery, "恢复文件元数据", tenantID, id)
	}
	return s.withFileLock(ctx, id, func(ctx context.Context, q execQuerier) error {
		key, status, err := loadDeletedObjectKey(ctx, q, tenantID, id)
		if err != nil {
			return err
		}
		if status != StatusDeleted {
			return ErrNotFound
		}
		if err := check(key); err != nil {
			return err
		}
		return execAffected(ctx, q, restoreQuery, "恢复文件元数据", tenantID, id)
	})
}

// PurgeOne 在文件级 advisory lock 内确认仍为 deleted，再删对象并物理删除元数据。
// 与 Restore 共用同一把锁，消除恢复与清理竞态。
func (s *PostgresStore) PurgeOne(ctx context.Context, tenantID, id string,
	deleteObject func(ctx context.Context, objectKey string) error) error {
	tenantID = strings.TrimSpace(tenantID)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(tenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	if deleteObject == nil {
		return fmt.Errorf("%w: 对象删除回调不能为空", ErrInvalidArgument)
	}
	return s.withFileLock(ctx, id, func(ctx context.Context, q execQuerier) error {
		key, status, err := loadDeletedObjectKey(ctx, q, tenantID, id)
		if err != nil {
			return err
		}
		if status != StatusDeleted {
			return ErrNotFound
		}
		if err := deleteObject(ctx, key); err != nil {
			return err
		}
		return execAffected(ctx, q, deletePurgedQuery, "物理删除文件元数据", tenantID, id)
	})
}

func execAffected(ctx context.Context, q execQuerier, query, action, tenantID, id string) error {
	result, err := q.ExecContext(ctx, query, tenantID, id)
	if err != nil {
		return fmt.Errorf("%s失败: %w", action, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取%s影响行数失败: %w", action, err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

type execQuerier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// 确保 *sql.DB 满足 execQuerier（无锁恢复路径）。
var _ execQuerier = (*sql.DB)(nil)

func advisoryFileKey(id string) int64 {
	u, err := uuid.Parse(id)
	if err != nil {
		return 0
	}
	var n uint64
	for i := 0; i < 8; i++ {
		n = n<<8 | uint64(u[i])
	}
	return int64(n)
}

func (s *PostgresStore) withFileLock(ctx context.Context, fileID string, fn func(context.Context, execQuerier) error) error {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取文件锁连接失败: %w", err)
	}
	defer func() { _ = conn.Close() }()
	key := advisoryFileKey(fileID)
	if key == 0 {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", key); err != nil {
		return fmt.Errorf("获取文件级锁失败: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", key)
	}()
	return fn(ctx, conn)
}

func loadDeletedObjectKey(ctx context.Context, q execQuerier, tenantID, id string) (objectKey, status string, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT object_key, status FROM files
         WHERE tenant_id = $1::uuid AND id = $2::uuid`,
		tenantID, id).Scan(&objectKey, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("读取待处理文件失败: %w", err)
	}
	return objectKey, status, nil
}

// ListPurgeCandidates 返回 deleted_at 早于 cutoff 的逻辑删除文件，按删除时间升序排列。
// cutoff 为空或 limit 越界视为参数错误；调用方负责先删除对象再物理删除元数据。
func (s *PostgresStore) ListPurgeCandidates(ctx context.Context, cutoff time.Time, limit int) ([]*PurgedFile, error) {
	if cutoff.IsZero() {
		return nil, fmt.Errorf("%w: 清理截止时间不能为空", ErrInvalidArgument)
	}
	if limit < 1 || limit > MaxPurgeBatch {
		return nil, fmt.Errorf("%w: 单批条数必须为 1..%d", ErrInvalidArgument, MaxPurgeBatch)
	}
	rows, err := s.db.QueryContext(ctx, listPurgeCandidatesQuery, cutoff.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("查询待清理文件失败: %w", err)
	}
	defer rows.Close()

	files := make([]*PurgedFile, 0, limit)
	for rows.Next() {
		var f PurgedFile
		if err := rows.Scan(&f.ID, &f.TenantID, &f.ObjectKey); err != nil {
			return nil, fmt.Errorf("扫描待清理文件失败: %w", err)
		}
		files = append(files, &f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历待清理文件失败: %w", err)
	}
	return files, nil
}

// DeletePurged 物理删除一条已逻辑删除的元数据。
// 影响行数为 0 表示记录已不存在或状态不符，返回 ErrNotFound 由调用方忽略。
func (s *PostgresStore) DeletePurged(ctx context.Context, tenantID, id string) error {
	tenantID = strings.TrimSpace(tenantID)
	id = strings.TrimSpace(id)
	if _, err := uuid.Parse(tenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(id); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	result, err := s.db.ExecContext(ctx, deletePurgedQuery, tenantID, id)
	if err != nil {
		return fmt.Errorf("物理删除文件元数据失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取物理删除影响行数失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ListObjectKeys 按对象键字典序返回 afterKey 之后的一批对象键，用于磁盘与元数据对账。
// afterKey 为空表示从头开始；limit 限定 1..MaxObjectKeyBatch。
func (s *PostgresStore) ListObjectKeys(ctx context.Context, afterKey string, limit int) ([]string, error) {
	if limit < 1 || limit > MaxObjectKeyBatch {
		return nil, fmt.Errorf("%w: 单批条数必须为 1..%d", ErrInvalidArgument, MaxObjectKeyBatch)
	}
	rows, err := s.db.QueryContext(ctx, listObjectKeysQuery, afterKey, limit)
	if err != nil {
		return nil, fmt.Errorf("查询对象键失败: %w", err)
	}
	defer rows.Close()

	keys := make([]string, 0, limit)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("扫描对象键失败: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历对象键失败: %w", err)
	}
	return keys, nil
}

// ExistsObjectKey 判断对象键是否仍被任何元数据引用，供对账删除前复核。
func (s *PostgresStore) ExistsObjectKey(ctx context.Context, objectKey string) (bool, error) {
	if strings.TrimSpace(objectKey) == "" {
		return false, fmt.Errorf("%w: 对象键不能为空", ErrInvalidArgument)
	}
	var exists int
	err := s.db.QueryRowContext(ctx, existsObjectKeyQuery, objectKey).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("判断对象键引用失败: %w", err)
	}
	return true, nil
}

// NormalizeSHA256 校验并归一化内容摘要：去空白、转小写，必须为 64 位十六进制。// 归一化后可直接用于等值查询，避免大小写差异导致查不到同一内容。
func NormalizeSHA256(raw string) (string, error) {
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

func validateInsert(m *FileMeta) error {
	if m == nil {
		return ErrInvalidArgument
	}
	if _, err := uuid.Parse(m.ID); err != nil {
		return fmt.Errorf("%w: 文件标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(m.TenantID); err != nil {
		return fmt.Errorf("%w: 租户标识必须为 UUID", ErrInvalidArgument)
	}
	if _, err := uuid.Parse(m.UploaderUserID); err != nil {
		return fmt.Errorf("%w: 上传者标识必须为 UUID", ErrInvalidArgument)
	}
	if strings.TrimSpace(m.FileName) == "" || strings.TrimSpace(m.ObjectKey) == "" ||
		strings.TrimSpace(m.ContentType) == "" {
		return ErrInvalidArgument
	}
	if len(m.SHA256) != 64 {
		return fmt.Errorf("%w: 内容摘要必须为 64 位十六进制", ErrInvalidArgument)
	}
	if m.SizeBytes < 0 {
		return fmt.Errorf("%w: 文件大小不能为负数", ErrInvalidArgument)
	}
	if m.Status != StatusActive {
		return fmt.Errorf("%w: 新文件状态只能为 %s", ErrInvalidArgument, StatusActive)
	}
	return nil
}
