// Package task 提供任务下达与回执的 PostgreSQL 存取。
// 所有查询强制携带 tenant_id 实现租户隔离；状态迁移在事务内对任务行加锁，
// 并按版本号做乐观并发校验，避免并发操作静默覆盖。
package task

import (
	"aggrelay/internal/event"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// StatusPending 表示任务已下达、尚未提交回执。
	StatusPending = "pending"
	// StatusSubmitted 表示任务已提交回执，等待验收。
	StatusSubmitted = "submitted"
	// StatusAccepted 表示回执验收通过，任务终态。
	StatusAccepted = "accepted"
	// StatusRejected 表示回执被驳回，可重新提交。
	StatusRejected = "rejected"
	// StatusCanceled 表示任务被取消，任务终态。
	StatusCanceled = "canceled"

	// MaxListLimit 是任务列表单页条数硬上限。
	MaxListLimit = 100
	// MaxTitleBytes 是任务标题与标题过滤的字节上限。
	MaxTitleBytes = maxTitleBytes
	// MaxReceipts 是单次返回的回执条数上限。
	MaxReceipts = 100

	maxTitleBytes       = 200
	maxDescriptionBytes = 4000
	maxContentBytes     = 4000
)

var (
	// ErrNotFound 表示任务不存在；调用方不得据此区分租户或任务标识。
	ErrNotFound = errors.New("任务不存在")
	// ErrInvalidArgument 表示任务参数无效。
	ErrInvalidArgument = errors.New("任务参数无效")
	// ErrConflict 表示当前状态不允许该迁移。
	ErrConflict = errors.New("任务状态冲突")
	// ErrForbidden 表示当前用户不是该操作的合法执行人。
	ErrForbidden = errors.New("当前用户无权执行该操作")
)

// Task 是一条任务，对应 tasks 表全部列。
type Task struct {
	ID             string
	TenantID       string
	Title          string
	Description    string
	AssigneeUserID string
	CreatorUserID  string
	Status         string
	DueAt          *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Version        int
}

// Receipt 是一条任务回执，对应 task_receipts 表全部列。
type Receipt struct {
	ID              string
	TenantID        string
	TaskID          string
	SubmitterUserID string
	Content         string
	CreatedAt       time.Time
}

// ValidStatus 判断状态取值是否属于任务状态机。
func ValidStatus(status string) bool {
	switch status {
	case StatusPending, StatusSubmitted, StatusAccepted, StatusRejected, StatusCanceled:
		return true
	default:
		return false
	}
}

const taskColumns = `id::text, tenant_id::text, title, description,
assignee_user_id::text, creator_user_id::text, status, due_at, created_at, updated_at, version`

// 创建时强制负责人与创建人属于同一租户且未删除，避免跨租户/幽灵用户引用。
const insertTaskQuery = `INSERT INTO tasks
(id, tenant_id, title, description, assignee_user_id, creator_user_id, status, due_at)
SELECT $1::uuid, $2::uuid, $3, $4, $5::uuid, $6::uuid, $7, $8
WHERE EXISTS (
    SELECT 1 FROM users
    WHERE id = $5::uuid AND tenant_id = $2::uuid AND deleted_at IS NULL
)
AND EXISTS (
    SELECT 1 FROM users
    WHERE id = $6::uuid AND tenant_id = $2::uuid AND deleted_at IS NULL
)
RETURNING ` + taskColumns

const findTaskQuery = `SELECT ` + taskColumns + `
FROM tasks
WHERE tenant_id = $1::uuid AND id = $2::uuid`

// selectTaskForUpdateQuery 在事务内锁定任务行，状态校验与迁移基于锁内快照。
const selectTaskForUpdateQuery = `SELECT ` + taskColumns + `
FROM tasks
WHERE tenant_id = $1::uuid AND id = $2::uuid
FOR UPDATE`

// updateTaskStatusQuery 以持锁时读到的版本号做二次校验，成功后版本自增。
const updateTaskStatusQuery = `UPDATE tasks
SET status = $4, version = version + 1, updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND version = $3
RETURNING ` + taskColumns

const listTaskSelectQuery = `SELECT ` + taskColumns + `
FROM tasks
WHERE tenant_id = $1::uuid
AND ($2 = '' OR status = $2)
AND ($3 = '' OR POSITION(lower($3) IN lower(title)) > 0)`

const listTaskQuery = listTaskSelectQuery + `
ORDER BY created_at DESC, id DESC
LIMIT $4`

const listTaskAfterQuery = listTaskSelectQuery + `
AND (created_at, id) < ($4::timestamptz, $5::uuid)
ORDER BY created_at DESC, id DESC
LIMIT $6`

const insertReceiptQuery = `INSERT INTO task_receipts
(id, tenant_id, task_id, submitter_user_id, content)
VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5)
RETURNING id::text, tenant_id::text, task_id::text, submitter_user_id::text, content, created_at`

const listReceiptsQuery = `SELECT id::text, tenant_id::text, task_id::text,
submitter_user_id::text, content, created_at
FROM task_receipts
WHERE tenant_id = $1::uuid AND task_id = $2::uuid
ORDER BY created_at ASC, id ASC
LIMIT $3`

// PostgresStore 基于唯一 database/sql 连接池存取任务与回执。
type PostgresStore struct {
	db           *sql.DB
	appendOutbox func(ctx context.Context, tx *sql.Tx, e *event.Event) error
}

// NewPostgresStore 使用进程内唯一连接池构造存储。
func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{db: db}
}

// WithOutbox 配置事务内 Outbox 追加器。未配置时不产生事件；
// 配置后任务创建与每次状态迁移都与事件写入同事务提交。
func (s *PostgresStore) WithOutbox(append func(ctx context.Context, tx *sql.Tx, e *event.Event) error) *PostgresStore {
	s.appendOutbox = append
	return s
}

// Create 写入一条新任务，状态固定为 pending，由数据库填充创建与更新时间。
// 配置了 Outbox 时，任务与 task.created 事件在同一事务内提交。
func (s *PostgresStore) Create(ctx context.Context, t *Task) error {
	if err := validateNewTask(t); err != nil {
		return err
	}
	var due any
	if t.DueAt != nil {
		due = t.DueAt.UTC()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启任务事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	created, err := scanTask(tx.QueryRowContext(ctx, insertTaskQuery,
		t.ID, t.TenantID, t.Title, t.Description, t.AssigneeUserID, t.CreatorUserID, t.Status, due))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: 负责人或创建人不属于当前组织", ErrInvalidArgument)
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return fmt.Errorf("写入任务失败: %w", err)
	}
	if err := s.appendTaskEvent(ctx, tx, created, "task.created"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交任务事务失败: %w", err)
	}
	*t = *created
	return nil
}

// GetByTenantAndID 按租户与任务标识查询任务。
// SQL 强制 WHERE tenant_id 与 id 同时过滤，跨租户访问等同任务不存在。
func (s *PostgresStore) GetByTenantAndID(ctx context.Context, tenantID, id string) (*Task, error) {
	if err := validateIDs(tenantID, id); err != nil {
		return nil, err
	}
	t, err := scanTask(s.db.QueryRowContext(ctx, findTaskQuery, tenantID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询任务失败: %w", err)
	}
	return t, nil
}

// ListOptions 描述任务列表的过滤与游标条件。
// Limit 为请求单页条数，存储层会多取一条供调用方判断是否还有下一页。
type ListOptions struct {
	Limit   int
	Status  string    // 非空时按状态精确过滤
	Title   string    // 非空时按标题子串大小写不敏感过滤
	After   time.Time // 非零时只返回排序位置在该时间与标识之后的记录
	AfterID string    // 与 After 配对的任务标识，必须是合法 UUID
}

// ListByTenant 按租户列出任务，按创建时间倒序、任务标识倒序稳定排序。
// SQL 强制 WHERE tenant_id 过滤，跨租户任务不可见；limit 限定 1..MaxListLimit；
// 游标必须同时提供 After 与 AfterID。
func (s *PostgresStore) ListByTenant(ctx context.Context, tenantID string, opts ListOptions) ([]*Task, error) {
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
	title := strings.TrimSpace(opts.Title)
	if len(title) > maxTitleBytes || !utf8.ValidString(title) {
		return nil, fmt.Errorf("%w: 标题过滤必须为不超过 %d 字节的合法 UTF-8", ErrInvalidArgument, maxTitleBytes)
	}

	fetch := opts.Limit + 1
	var (
		rows *sql.Rows
		err  error
	)
	if opts.After.IsZero() {
		rows, err = s.db.QueryContext(ctx, listTaskQuery, tenantID, status, title, fetch)
	} else {
		afterID := strings.TrimSpace(opts.AfterID)
		if _, parseErr := uuid.Parse(afterID); parseErr != nil {
			return nil, fmt.Errorf("%w: 游标任务标识必须为 UUID", ErrInvalidArgument)
		}
		rows, err = s.db.QueryContext(ctx, listTaskAfterQuery, tenantID, status, title,
			opts.After.UTC(), afterID, fetch)
	}
	if err != nil {
		return nil, fmt.Errorf("查询任务列表失败: %w", err)
	}
	defer rows.Close()

	tasks := make([]*Task, 0, fetch)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("扫描任务失败: %w", err)
		}
		tasks = append(tasks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历任务列表失败: %w", err)
	}
	return tasks, nil
}

// ListReceipts 返回租户内某任务的全部回执，按提交时间正序排列。
func (s *PostgresStore) ListReceipts(ctx context.Context, tenantID, taskID string) ([]*Receipt, error) {
	if err := validateIDs(tenantID, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, listReceiptsQuery, tenantID, taskID, MaxReceipts)
	if err != nil {
		return nil, fmt.Errorf("查询任务回执失败: %w", err)
	}
	defer rows.Close()

	receipts := make([]*Receipt, 0, 8)
	for rows.Next() {
		var r Receipt
		if err := rows.Scan(&r.ID, &r.TenantID, &r.TaskID, &r.SubmitterUserID, &r.Content, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("扫描任务回执失败: %w", err)
		}
		receipts = append(receipts, &r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历任务回执失败: %w", err)
	}
	return receipts, nil
}

// SubmitReceipt 在执行人即任务负责人且状态允许时提交回执，并把任务迁移为 submitted。
// 整个过程在单个事务内对任务行加锁，同一任务并发提交只会有一个成功。
func (s *PostgresStore) SubmitReceipt(ctx context.Context, tenantID, taskID, submitterID, content string) (*Task, *Receipt, error) {
	if err := validateIDs(tenantID, taskID, submitterID); err != nil {
		return nil, nil, err
	}
	if !validContent(content) {
		return nil, nil, fmt.Errorf("%w: 回执内容必须为 1..%d 字节的合法 UTF-8", ErrInvalidArgument, maxContentBytes)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("开启任务事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, err := lockTask(ctx, tx, tenantID, taskID)
	if err != nil {
		return nil, nil, err
	}
	if current.AssigneeUserID != submitterID {
		return nil, nil, ErrForbidden
	}
	if current.Status != StatusPending && current.Status != StatusRejected {
		return nil, nil, ErrConflict
	}

	receipt, err := scanReceipt(tx.QueryRowContext(ctx, insertReceiptQuery,
		uuid.NewString(), tenantID, taskID, submitterID, content))
	if err != nil {
		return nil, nil, fmt.Errorf("写入任务回执失败: %w", err)
	}
	updated, err := applyStatus(ctx, tx, tenantID, taskID, current.Version, StatusSubmitted)
	if err != nil {
		return nil, nil, err
	}
	if err := s.appendTaskEvent(ctx, tx, updated, "task.receipt.submitted"); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, fmt.Errorf("提交任务事务失败: %w", err)
	}
	return updated, receipt, nil
}

// Accept 由任务创建人验收 submitted 任务，迁移为 accepted。
func (s *PostgresStore) Accept(ctx context.Context, tenantID, taskID, actorID string) (*Task, error) {
	return s.transition(ctx, tenantID, taskID, actorID,
		[]string{StatusSubmitted}, StatusAccepted)
}

// Reject 由任务创建人驳回 submitted 任务，迁移为 rejected 以允许重新提交。
func (s *PostgresStore) Reject(ctx context.Context, tenantID, taskID, actorID string) (*Task, error) {
	return s.transition(ctx, tenantID, taskID, actorID,
		[]string{StatusSubmitted}, StatusRejected)
}

// Cancel 由任务创建人取消 pending 或 submitted 任务，迁移为 canceled。
func (s *PostgresStore) Cancel(ctx context.Context, tenantID, taskID, actorID string) (*Task, error) {
	return s.transition(ctx, tenantID, taskID, actorID,
		[]string{StatusPending, StatusSubmitted}, StatusCanceled)
}

// transition 是仅创建人可执行的通用状态迁移：锁行、校验执行人与来源状态、
// 按锁内版本号更新状态，任一步失败都不提交事务。
func (s *PostgresStore) transition(ctx context.Context, tenantID, taskID, actorID string,
	allowed []string, target string) (*Task, error) {
	if err := validateIDs(tenantID, taskID, actorID); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启任务事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	current, err := lockTask(ctx, tx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if current.CreatorUserID != actorID {
		return nil, ErrForbidden
	}
	allowedCurrent := false
	for _, status := range allowed {
		if current.Status == status {
			allowedCurrent = true
			break
		}
	}
	if !allowedCurrent {
		return nil, ErrConflict
	}

	updated, err := applyStatus(ctx, tx, tenantID, taskID, current.Version, target)
	if err != nil {
		return nil, err
	}
	if err := s.appendTaskEvent(ctx, tx, updated, taskEventType(target)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交任务事务失败: %w", err)
	}
	return updated, nil
}

// taskEventType 把任务目标状态映射为稳定的事件类型。
func taskEventType(status string) string {
	switch status {
	case StatusAccepted:
		return "task.accepted"
	case StatusRejected:
		return "task.rejected"
	case StatusCanceled:
		return "task.canceled"
	default:
		return "task.updated"
	}
}

// appendTaskEvent 在业务事务内追加任务事件。未配置 Outbox 时为空操作；
// source_event_id 由任务标识与版本号组成，重复追加同一版本会被唯一约束拒绝。
func (s *PostgresStore) appendTaskEvent(ctx context.Context, tx *sql.Tx, t *Task, eventType string) error {
	if s.appendOutbox == nil {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"task_id":          t.ID,
		"status":           t.Status,
		"version":          t.Version,
		"title":            t.Title,
		"assignee_user_id": t.AssigneeUserID,
		"creator_user_id":  t.CreatorUserID,
	})
	if err != nil {
		return fmt.Errorf("编码任务事件载荷失败: %w", err)
	}
	return s.appendOutbox(ctx, tx, &event.Event{
		TenantID:      t.TenantID,
		EventType:     eventType,
		EventVersion:  1,
		SourceSystem:  "aggrelay-api",
		SourceEventID: t.ID + ":" + strconv.Itoa(t.Version),
		AggregateType: "task",
		AggregateID:   t.ID,
		Payload:       payload,
		OccurredAt:    time.Now().UTC(),
	})
}

// lockTask 在事务内读取并锁定任务行；不存在统一返回 ErrNotFound。
func lockTask(ctx context.Context, tx *sql.Tx, tenantID, taskID string) (*Task, error) {
	t, err := scanTask(tx.QueryRowContext(ctx, selectTaskForUpdateQuery, tenantID, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("锁定任务失败: %w", err)
	}
	return t, nil
}

// applyStatus 按持锁时读到的版本号更新状态；版本不一致视为并发冲突。
func applyStatus(ctx context.Context, tx *sql.Tx, tenantID, taskID string, version int, target string) (*Task, error) {
	updated, err := scanTask(tx.QueryRowContext(ctx, updateTaskStatusQuery, tenantID, taskID, version, target))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, fmt.Errorf("更新任务状态失败: %w", err)
	}
	return updated, nil
}

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的扫描能力。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(scanner rowScanner) (*Task, error) {
	var (
		t   Task
		due sql.NullTime
	)
	if err := scanner.Scan(&t.ID, &t.TenantID, &t.Title, &t.Description,
		&t.AssigneeUserID, &t.CreatorUserID, &t.Status, &due,
		&t.CreatedAt, &t.UpdatedAt, &t.Version); err != nil {
		return nil, err
	}
	if due.Valid {
		value := due.Time
		t.DueAt = &value
	}
	return &t, nil
}

func scanReceipt(scanner rowScanner) (*Receipt, error) {
	var r Receipt
	if err := scanner.Scan(&r.ID, &r.TenantID, &r.TaskID, &r.SubmitterUserID,
		&r.Content, &r.CreatedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

func validateNewTask(t *Task) error {
	if t == nil {
		return ErrInvalidArgument
	}
	if err := validateIDs(t.TenantID, t.ID, t.AssigneeUserID, t.CreatorUserID); err != nil {
		return err
	}
	if !validTitle(t.Title) {
		return fmt.Errorf("%w: 标题必须为 1..%d 字节的合法 UTF-8，且不含换行或控制字符", ErrInvalidArgument, maxTitleBytes)
	}
	if !validDescription(t.Description) {
		return fmt.Errorf("%w: 描述必须为不超过 %d 字节的合法 UTF-8", ErrInvalidArgument, maxDescriptionBytes)
	}
	if t.Status != StatusPending {
		return fmt.Errorf("%w: 新任务状态只能为 %s", ErrInvalidArgument, StatusPending)
	}
	return nil
}

func validateIDs(ids ...string) error {
	for _, id := range ids {
		if _, err := uuid.Parse(strings.TrimSpace(id)); err != nil {
			return fmt.Errorf("%w: 标识必须为 UUID", ErrInvalidArgument)
		}
	}
	return nil
}

func validTitle(title string) bool {
	if len(title) == 0 || len(title) > maxTitleBytes || !utf8.ValidString(title) {
		return false
	}
	for _, c := range title {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func validDescription(description string) bool {
	return len(description) <= maxDescriptionBytes && utf8.ValidString(description) &&
		!strings.ContainsRune(description, 0)
}

func validContent(content string) bool {
	return len(content) >= 1 && len(content) <= maxContentBytes &&
		utf8.ValidString(content) && !strings.ContainsRune(content, 0)
}
