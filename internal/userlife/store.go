package userlife

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
)

// Account 是生命周期接口返回的用户状态视图。
type Account struct {
	ID                 string     `json:"id"`
	TenantID           string     `json:"tenant_id"`
	Username           string     `json:"username"`
	Status             string     `json:"status"`
	StatusReason       string     `json:"status_reason"`
	StatusRemark       string     `json:"status_remark"`
	StatusUntil        *time.Time `json:"status_until,omitempty"`
	StatusChangedAt    *time.Time `json:"status_changed_at,omitempty"`
	StatusChangedBy    string     `json:"status_changed_by,omitempty"`
	CloseRequestedAt   *time.Time `json:"close_requested_at,omitempty"`
	CloseRequestedBy   string     `json:"close_requested_by,omitempty"`
	LockedUntil        *time.Time `json:"locked_until,omitempty"`
	DeletedAt          *time.Time `json:"deleted_at,omitempty"`
	SecurityEpoch      int64      `json:"security_epoch"`
	MustChangePassword bool       `json:"must_change_password"`
}

// StatusLog 是不可变的用户状态变更流水。
type StatusLog struct {
	ID               string          `json:"id"`
	TenantID         string          `json:"tenant_id"`
	UserID           string          `json:"user_id"`
	FromStatus       string          `json:"from_status"`
	ToStatus         string          `json:"to_status"`
	Operation        string          `json:"operation"`
	OperatorID       string          `json:"operator_id,omitempty"`
	OperatorUsername string          `json:"operator_username"`
	Reason           string          `json:"reason"`
	Remark           string          `json:"remark"`
	ClientIP         string          `json:"client_ip,omitempty"`
	RequestID        string          `json:"request_id"`
	Metadata         json.RawMessage `json:"metadata"`
	CreatedAt        time.Time       `json:"created_at"`
}

// TransitionInput 描述一次受控生命周期迁移。
type TransitionInput struct {
	TenantID  string
	UserID    string
	Operation string
	Reason    string
	Remark    string
	Until     *time.Time
	Confirm   bool

	ActorUserID      string
	OperatorID       string
	OperatorUsername string
	ClientIP         string
	RequestID        string
	ActorIsAdmin     bool
	ActorRoles       []string
}

// RoleReader 用于注入派生平台的目标用户角色来源。
type RoleReader interface {
	RolesForUser(ctx context.Context, tenantID, userID string) ([]string, error)
}

// Option 配置 PostgresStore 的可插拔依赖。
type Option func(*PostgresStore)

// WithCloseGuards 注册派生业务注销守卫。
func WithCloseGuards(guards ...CloseGuard) Option {
	return func(s *PostgresStore) {
		s.closeGuards = append(s.closeGuards, guards...)
	}
}

// WithRoleReader 替换默认的 Casbin 角色读取实现。
func WithRoleReader(reader RoleReader) Option {
	return func(s *PostgresStore) { s.roleReader = reader }
}

// AfterTransitionHook 在状态迁移事务提交成功后执行（不在事务内）。
// 用于清理 MFA 挑战态、断开长连接等；失败只记日志，不回滚已提交状态。
type AfterTransitionHook func(ctx context.Context, tenantID, userID, operation string, account *Account) error

// WithAfterTransition 注册迁移后副作用钩子。
func WithAfterTransition(hooks ...AfterTransitionHook) Option {
	return func(s *PostgresStore) {
		s.afterHooks = append(s.afterHooks, hooks...)
	}
}

// PostgresStore 在同一事务内完成用户更新和状态流水追加。
type PostgresStore struct {
	db               *sql.DB
	closeGuards      []CloseGuard
	lastAdmin        *LastAdminGuard
	roleReader       RoleReader
	anonymizeOnClose bool
	afterHooks       []AfterTransitionHook
}

// NewPostgresStore 构造生命周期存储。最后 active admin 保护默认启用。
func NewPostgresStore(db *sql.DB, options ...Option) *PostgresStore {
	store := &PostgresStore{db: db, lastAdmin: NewLastAdminGuard(db)}
	for _, option := range options {
		if option != nil {
			option(store)
		}
	}
	return store
}

const accountColumns = `id::text, tenant_id::text, username, status,
status_reason, status_remark, status_until, status_changed_at,
COALESCE(status_changed_by::text, ''), close_requested_at,
COALESCE(close_requested_by::text, ''), locked_until, deleted_at,
security_epoch, must_change_password`

const getAccountQuery = `SELECT ` + accountColumns + `
FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid`

// Get 返回用户当前生命周期状态；closed 软删除用户仍可读取。
func (s *PostgresStore) Get(ctx context.Context, tenantID, userID string) (*Account, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	account, err := scanAccount(s.db.QueryRowContext(ctx, getAccountQuery, tenantID, userID))
	if err != nil {
		return nil, err
	}
	return account, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(row rowScanner) (*Account, error) {
	var (
		account                                      Account
		statusUntil, statusChangedAt, closeRequested sql.NullTime
		lockedUntil, deletedAt                       sql.NullTime
	)
	err := row.Scan(
		&account.ID, &account.TenantID, &account.Username, &account.Status,
		&account.StatusReason, &account.StatusRemark, &statusUntil, &statusChangedAt,
		&account.StatusChangedBy, &closeRequested, &account.CloseRequestedBy,
		&lockedUntil, &deletedAt, &account.SecurityEpoch, &account.MustChangePassword,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取用户生命周期状态失败: %w", err)
	}
	account.StatusUntil = nullableTime(statusUntil)
	account.StatusChangedAt = nullableTime(statusChangedAt)
	account.CloseRequestedAt = nullableTime(closeRequested)
	account.LockedUntil = nullableTime(lockedUntil)
	account.DeletedAt = nullableTime(deletedAt)
	return &account, nil
}

func nullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	result := value.Time.UTC()
	return &result
}

const lockAccountQuery = `SELECT ` + accountColumns + `
FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid FOR UPDATE`

const updateAccountQuery = `UPDATE users SET
status = $3,
status_reason = $4,
status_remark = $5,
status_until = CASE WHEN $8 = 'freeze' THEN $6::timestamptz ELSE NULL END,
status_changed_at = now(),
status_changed_by = NULLIF($7, '')::uuid,
close_requested_at = CASE
  WHEN $8 = 'close_request' THEN now()
  WHEN $8 IN ('close_cancel', 'close_confirm', 'restore_closed') THEN NULL
  ELSE close_requested_at END,
close_requested_by = CASE
  WHEN $8 = 'close_request' THEN NULLIF($7, '')::uuid
  WHEN $8 IN ('close_cancel', 'close_confirm', 'restore_closed') THEN NULL
  ELSE close_requested_by END,
deleted_at = CASE
  WHEN $8 = 'close_confirm' THEN now()
  WHEN $8 = 'restore_closed' THEN NULL
  ELSE deleted_at END,
must_change_password = CASE WHEN $8 = 'restore_closed' THEN true ELSE must_change_password END,
security_epoch = security_epoch + 1,
updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid
RETURNING ` + accountColumns

const insertStatusLogQuery = `INSERT INTO user_status_logs (
id, tenant_id, user_id, from_status, to_status, operation, operator_id,
operator_username, reason, remark, client_ip, request_id, metadata, created_at
) VALUES (
gen_random_uuid(), $1::uuid, $2::uuid, $3, $4, $5, NULLIF($6, '')::uuid,
$7, $8, $9, NULLIF($10, '')::inet, $11, $12::jsonb, now()
)`

// Transition 校验权限、状态机和守卫，并原子更新 users 与 user_status_logs。
func (s *PostgresStore) Transition(ctx context.Context, input TransitionInput) (*Account, error) {
	input = normalizeTransitionInput(input)
	if err := validateTransitionInput(input); err != nil {
		return nil, err
	}
	if IsAdminOnlyOperation(input.Operation) && !actorIsAdmin(input) {
		return nil, ErrForbidden
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启用户状态事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 同租户生命周期及角色变更串行化，避免并发操作同时绕过最后管理员保护。
	var lockedTenant string
	err = tx.QueryRowContext(ctx,
		`SELECT id::text FROM tenants WHERE id = $1::uuid FOR UPDATE`, input.TenantID).
		Scan(&lockedTenant)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("锁定租户生命周期变更失败: %w", err)
	}

	current, err := scanAccount(tx.QueryRowContext(
		ctx, lockAccountQuery, input.TenantID, input.UserID,
	))
	if err != nil {
		return nil, err
	}
	if current.DeletedAt != nil && current.Status != StatusClosed {
		return nil, ErrNotFound
	}
	toStatus, err := NextStatus(current.Status, input.Operation)
	if err != nil {
		return nil, err
	}
	if input.Operation == OperationCloseCancel {
		toStatus, err = closeCancelTarget(ctx, tx, input.TenantID, input.UserID)
		if err != nil {
			return nil, err
		}
	}

	actorID := input.ActorUserID
	if actorID == "" {
		actorID = input.OperatorID
	}
	if actorID == input.UserID && !CanLogin(toStatus) {
		return nil, ErrSelfLockout
	}
	if IsRestrictiveOperation(input.Operation) && !actorIsAdmin(input) {
		roles, roleErr := s.rolesForUser(ctx, tx, input.TenantID, input.UserID)
		if roleErr != nil {
			return nil, roleErr
		}
		if contains(roles, "admin") {
			return nil, ErrTargetAdmin
		}
	}

	if current.Status == StatusActive && toStatus != StatusActive {
		blockers, guardErr := s.lastAdmin.check(ctx, tx, input.TenantID, input.UserID)
		if guardErr != nil {
			return nil, guardErr
		}
		if blockers.Blocking {
			if input.Operation == OperationCloseRequest {
				return nil, &CloseBlockedError{Blockers: blockers.Items}
			}
			return nil, ErrLastAdmin
		}
	}

	guardNames, err := s.runCloseGuards(ctx, input)
	if err != nil {
		return nil, err
	}
	metadata, err := transitionMetadata(input, current.Status, guardNames)
	if err != nil {
		return nil, err
	}

	updated, err := scanAccount(tx.QueryRowContext(
		ctx, updateAccountQuery,
		input.TenantID, input.UserID, toStatus, input.Reason, input.Remark,
		input.Until, input.OperatorID, input.Operation,
	))
	if err != nil {
		return nil, fmt.Errorf("更新用户生命周期状态失败: %w", err)
	}
	if s.shouldAnonymizeOnClose(input.Operation) {
		if err := validateClosedDisplayName(input.UserID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(
			ctx, anonymizeOnCloseQuery,
			input.TenantID, input.UserID, closedDisplayName(input.UserID), closedPasswordPlaceholder,
		); err != nil {
			return nil, fmt.Errorf("注销账户匿名化失败: %w", err)
		}
		metadata, err = mergeJSONMaps(metadata, anonymizeMetadataFlag())
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(
		ctx, insertStatusLogQuery,
		input.TenantID, input.UserID, current.Status, toStatus, input.Operation,
		input.OperatorID, input.OperatorUsername, input.Reason, input.Remark,
		input.ClientIP, input.RequestID, string(metadata),
	); err != nil {
		return nil, fmt.Errorf("写入用户状态流水失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交用户状态事务失败: %w", err)
	}
	s.runAfterTransitionHooks(ctx, input.TenantID, input.UserID, input.Operation, updated)
	return updated, nil
}

func (s *PostgresStore) runAfterTransitionHooks(
	ctx context.Context, tenantID, userID, operation string, account *Account,
) {
	for _, hook := range s.afterHooks {
		if hook == nil {
			continue
		}
		if err := hook(ctx, tenantID, userID, operation, account); err != nil {
			// 状态已提交；副作用失败不得伪装成迁移失败。
			logx.Errorf("用户生命周期后置钩子失败 tenant=%s user=%s op=%s: %v",
				tenantID, userID, operation, err)
		}
	}
}

func (s *PostgresStore) runCloseGuards(
	ctx context.Context, input TransitionInput,
) ([]string, error) {
	if input.Operation != OperationCloseRequest && input.Operation != OperationCloseConfirm {
		return nil, nil
	}
	names := make([]string, 0, len(s.closeGuards))
	items := make([]CloseBlockerItem, 0)
	for _, guard := range s.closeGuards {
		if guard == nil {
			continue
		}
		result, err := guard.Check(ctx, input.TenantID, input.UserID)
		if err != nil {
			return nil, fmt.Errorf("注销守卫 %s 检查失败: %w", guard.Name(), err)
		}
		names = append(names, guard.Name())
		if result.Blocking {
			items = append(items, result.Items...)
		}
	}
	if len(items) > 0 {
		return nil, &CloseBlockedError{Blockers: items}
	}
	return names, nil
}

func (s *PostgresStore) rolesForUser(
	ctx context.Context, tx *sql.Tx, tenantID, userID string,
) ([]string, error) {
	if s.roleReader != nil {
		roles, err := s.roleReader.RolesForUser(ctx, tenantID, userID)
		if err != nil {
			return nil, fmt.Errorf("读取目标用户角色失败: %w", err)
		}
		return roles, nil
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT v1 FROM casbin_rule
         WHERE ptype = 'g' AND v0 = $1 AND v2 = $2 ORDER BY v1`,
		userID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("读取目标用户角色失败: %w", err)
	}
	defer rows.Close()
	roles := make([]string, 0)
	for rows.Next() {
		var role string
		if err := rows.Scan(&role); err != nil {
			return nil, fmt.Errorf("读取目标用户角色失败: %w", err)
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取目标用户角色失败: %w", err)
	}
	return roles, nil
}

func closeCancelTarget(ctx context.Context, tx *sql.Tx, tenantID, userID string) (string, error) {
	var source string
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(metadata->>'from_before_close', 'active')
         FROM user_status_logs
         WHERE tenant_id = $1::uuid AND user_id = $2::uuid AND operation = 'close_request'
         ORDER BY created_at DESC, id DESC LIMIT 1`,
		tenantID, userID).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return StatusActive, nil
	}
	if err != nil {
		return "", fmt.Errorf("读取注销前状态失败: %w", err)
	}
	switch source {
	case StatusActive, StatusFrozen, StatusDisabled, StatusLocked:
		return source, nil
	default:
		return StatusActive, nil
	}
}

func transitionMetadata(input TransitionInput, fromStatus string, guards []string) ([]byte, error) {
	metadata := map[string]any{}
	if input.Until != nil {
		metadata["until"] = input.Until.UTC().Format(time.RFC3339Nano)
	}
	if input.Operation == OperationCloseRequest {
		metadata["from_before_close"] = fromStatus
	}
	if len(guards) > 0 {
		metadata["guards_checked"] = guards
	}
	raw, err := json.Marshal(metadata)
	if err != nil {
		return nil, fmt.Errorf("序列化状态流水元数据失败: %w", err)
	}
	return raw, nil
}

func mergeJSONMaps(base []byte, extra map[string]any) ([]byte, error) {
	merged := map[string]any{}
	if len(base) > 0 {
		if err := json.Unmarshal(base, &merged); err != nil {
			return nil, fmt.Errorf("解析状态流水元数据失败: %w", err)
		}
	}
	for key, value := range extra {
		merged[key] = value
	}
	raw, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("合并状态流水元数据失败: %w", err)
	}
	return raw, nil
}

func normalizeTransitionInput(input TransitionInput) TransitionInput {
	input.TenantID = strings.TrimSpace(input.TenantID)
	input.UserID = strings.TrimSpace(input.UserID)
	input.Operation = strings.TrimSpace(input.Operation)
	input.Reason = strings.TrimSpace(input.Reason)
	input.Remark = strings.TrimSpace(input.Remark)
	input.ActorUserID = strings.TrimSpace(input.ActorUserID)
	input.OperatorID = strings.TrimSpace(input.OperatorID)
	input.OperatorUsername = strings.TrimSpace(input.OperatorUsername)
	input.ClientIP = strings.TrimSpace(input.ClientIP)
	input.RequestID = strings.TrimSpace(input.RequestID)
	return input
}

func validateTransitionInput(input TransitionInput) error {
	if !validUUID(input.TenantID) || !validUUID(input.UserID) {
		return ErrInvalidArgument
	}
	if input.ActorUserID != "" && !validUUID(input.ActorUserID) {
		return ErrInvalidArgument
	}
	if input.OperatorID != "" && !validUUID(input.OperatorID) {
		return ErrInvalidArgument
	}
	if !input.Confirm {
		return ErrConfirmationRequired
	}
	if utf8.RuneCountInString(input.Reason) < 4 || len(input.Reason) > 500 {
		return ErrReasonRequired
	}
	if len(input.Remark) > 2000 || len(input.OperatorUsername) > 128 ||
		len(input.RequestID) > 128 {
		return ErrInvalidArgument
	}
	if input.Until != nil && input.Operation != OperationFreeze {
		return fmt.Errorf("%w: until 只适用于冻结操作", ErrInvalidArgument)
	}
	return nil
}

func actorIsAdmin(input TransitionInput) bool {
	// ActorIsAdmin 必须由已授权的 API 层显式判定；不能仅凭请求携带的角色名
	// 提升极高风险操作权限。
	return input.ActorIsAdmin
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func validUUID(value string) bool {
	_, err := uuid.Parse(value)
	return err == nil
}

// ListLogs 按时间倒序返回用户的状态变更流水。
func (s *PostgresStore) ListLogs(
	ctx context.Context, tenantID, userID string, limit int,
) ([]StatusLog, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id::text, tenant_id::text, user_id::text, from_status, to_status,
         operation, COALESCE(operator_id::text, ''), operator_username, reason,
         remark, COALESCE(client_ip::text, ''), request_id, metadata, created_at
         FROM user_status_logs
         WHERE tenant_id = $1::uuid AND user_id = $2::uuid
         ORDER BY created_at DESC, id DESC LIMIT $3`,
		tenantID, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("查询用户状态流水失败: %w", err)
	}
	defer rows.Close()
	logs := make([]StatusLog, 0)
	for rows.Next() {
		var log StatusLog
		if err := rows.Scan(
			&log.ID, &log.TenantID, &log.UserID, &log.FromStatus, &log.ToStatus,
			&log.Operation, &log.OperatorID, &log.OperatorUsername, &log.Reason,
			&log.Remark, &log.ClientIP, &log.RequestID, &log.Metadata, &log.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("读取用户状态流水失败: %w", err)
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户状态流水失败: %w", err)
	}
	return logs, nil
}

// BumpSecurityEpoch 原子抬升安全纪元，使旧 JWT 立即失效。
func (s *PostgresStore) BumpSecurityEpoch(ctx context.Context, tenantID, userID string) error {
	if !validUUID(tenantID) || !validUUID(userID) {
		return ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx,
		`UPDATE users SET security_epoch = security_epoch + 1, updated_at = now()
         WHERE tenant_id = $1::uuid AND id = $2::uuid`,
		tenantID, userID)
	if err != nil {
		return fmt.Errorf("抬升用户安全纪元失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("读取安全纪元更新结果失败: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}
