// Package rbac 提供「用户 / 角色 / 功能」三类设置的可配置数据访问层。
//
// 事实源约定（与 deploy/migrations/0016 及 internal/authz/adapter.go 严格一致）：
//   - casbin_rule 的 p 规则：v0=角色, v1=租户, v2=对象, v3=动作；
//   - casbin_rule 的 g 规则：v0=用户, v1=角色, v2=租户；
//   - roles / permission_catalog 只保存元数据，不复制授权事实，避免双写不一致。
//
// 所有批量授权与设置变更都在单个数据库事务内完成，变更前后快照与审计记录同事务写入；
// 提交成功后由调用方触发 Enforcer.Reload()，让内存模型与数据库事实源对齐。
package rbac

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/authz"
	"aggrelay/internal/db"
	"aggrelay/internal/user"
)

// 与 permission_catalog_code_check 对齐（空串在 Resolve 入口另行拒绝）。
var permissionCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{1,127}$`)

var (
	// ErrNotFound 表示目标不存在；跨租户与不存在统一返回此错误，避免探测。
	ErrNotFound = errors.New("目标不存在")
	// ErrConflict 表示唯一键冲突（同名角色、重复功能点等）。
	ErrConflict = errors.New("名称已存在")
	// ErrClosedIdentity 表示用户名或邮箱属于已注销账户，不能再次创建。
	ErrClosedIdentity = errors.New("已注销账户不能再次注册")
	// ErrInvalidArgument 表示输入不合法。
	ErrInvalidArgument = errors.New("参数不合法")
	// ErrProtectedRole 表示内置角色禁止删除或改名。
	ErrProtectedRole = errors.New("内置角色不可删除或改名")
	// ErrRoleInUse 表示角色仍被用户绑定或仍持有权限策略。
	ErrRoleInUse = errors.New("角色仍被引用，请先解除绑定或清空权限")
	// ErrLastAdmin 表示变更会使租户失去最后一名有效超级管理员。
	ErrLastAdmin = errors.New("必须保留至少一名有效超级管理员")
)

// Role 是角色定义及其运行时统计（权限数、绑定用户数）。
type Role struct {
	ID              string    `json:"id"`
	TenantID        string    `json:"tenant_id"`
	Name            string    `json:"name"`
	DisplayName     string    `json:"display_name"`
	Description     string    `json:"description"`
	IsSystem        bool      `json:"is_system"`
	IsDefault       bool      `json:"is_default"`
	Enabled         bool      `json:"enabled"`
	SortOrder       int       `json:"sort_order"`
	PermissionCount int       `json:"permission_count"`
	UserCount       int       `json:"user_count"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// RoleInput 是可修改的角色设置。Name 只在创建时生效，内置角色不可改名。
type RoleInput struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	IsDefault   bool   `json:"is_default"`
	Enabled     bool   `json:"enabled"`
	SortOrder   int    `json:"sort_order"`
}

// PermissionPoint 是功能点登记项。Enabled 只控制权限矩阵展示，不是授权开关。
// Code 为可选语义权限码（双轨兼容）；鉴权事实源仍是 object+action。
type PermissionPoint struct {
	ID          int64     `json:"id"`
	Object      string    `json:"object"`
	Action      string    `json:"action"`
	Module      string    `json:"module"`
	Label       string    `json:"label"`
	Description string    `json:"description"`
	IsSensitive bool      `json:"is_sensitive"`
	Enabled     bool      `json:"enabled"`
	SortOrder   int       `json:"sort_order"`
	InUse       bool      `json:"in_use"`
	Code        string    `json:"code,omitempty"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// PermissionInput 是可修改的功能点设置。Object/Action 不可修改，避免产生幽灵策略。
type PermissionInput struct {
	Module      string `json:"module"`
	Label       string `json:"label"`
	Description string `json:"description"`
	IsSensitive bool   `json:"is_sensitive"`
	Enabled     bool   `json:"enabled"`
	SortOrder   int    `json:"sort_order"`
}

// UserSettings 是用户的完整可配置资料，绝不包含密码哈希。
type UserSettings struct {
	ID                  string     `json:"id"`
	TenantID            string     `json:"tenant_id"`
	Username            string     `json:"username"`
	DisplayName         string     `json:"display_name"`
	Email               string     `json:"email"`
	Phone               string     `json:"phone"`
	Locale              string     `json:"locale"`
	Timezone            string     `json:"timezone"`
	Notes               string     `json:"notes"`
	Status              string     `json:"status"`
	MustChangePassword  bool       `json:"must_change_password"`
	FailedLoginAttempts int        `json:"failed_login_attempts"`
	Roles               []string   `json:"roles"`
	LastLoginAt         *time.Time `json:"last_login_at"`
	PasswordChangedAt   *time.Time `json:"password_changed_at"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// UserInput 是可修改的用户设置。
type UserInput struct {
	DisplayName        string `json:"display_name"`
	Email              string `json:"email"`
	Phone              string `json:"phone"`
	Locale             string `json:"locale"`
	Timezone           string `json:"timezone"`
	Notes              string `json:"notes"`
	Status             string `json:"status"`
	MustChangePassword bool   `json:"must_change_password"`
}

// PolicyInput 是一条角色权限策略。
type PolicyInput struct {
	Object string `json:"object"`
	Action string `json:"action"`
}

// Change 是一条与业务变更同事务写入的审计记录。
type Change struct {
	// ActorTenant 是审计记录的租户；系统级功能清单设置没有租户参数，必须显式提供。
	ActorTenant   string
	ActorID       string
	ActorUsername string
	Action        string
	Resource      string
	Reason        string
	RequestID     string
	TargetType    string
	TargetID      string
	Before        any
	After         any
}

// AuditEntry 是审计查询返回的一行。
type AuditEntry struct {
	ID            string    `json:"id"`
	Action        string    `json:"action"`
	Resource      string    `json:"resource"`
	Result        string    `json:"result"`
	Reason        string    `json:"reason"`
	ActorID       string    `json:"actor_id"`
	ActorUsername string    `json:"actor_username"`
	TargetType    string    `json:"target_type"`
	TargetID      string    `json:"target_id"`
	RequestID     string    `json:"request_id"`
	CreatedAt     time.Time `json:"created_at"`
}

// AuditQuery 是审计列表过滤条件。
type AuditQuery struct {
	Limit      int
	Action     string
	TargetType string
	TargetID   string
	ActorID    string
}

// Store 基于唯一 database/sql 连接池提供可配置设置读写。
type Store struct {
	db      *sql.DB
	version *authz.PolicyVersion
}

// NewStore 构造设置存储。
func NewStore(db *sql.DB) *Store {
	return &Store{db: db, version: authz.NewPolicyVersion(db)}
}

// Create 保留旧用户创建存储接口；新管理端应使用 CreateUserWithRoles。
func (s *Store) Create(ctx context.Context, u *user.User) error {
	return user.NewPostgresStore(s.db).Create(ctx, u)
}

func validUUID(raw string) bool {
	_, err := uuid.Parse(strings.TrimSpace(raw))
	return err == nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

const roleSelect = `SELECT role_id::text, tenant_id, name, display_name, description,
is_system, is_default, enabled, sort_order, permission_count::int, user_count::int,
created_at, updated_at FROM v_roles_catalog WHERE tenant_id = $1`

// ListRoles 返回租户内全部角色定义（含权限数与绑定用户数），按排序与名称稳定排列。
func (s *Store) ListRoles(ctx context.Context, tenantID string) ([]Role, error) {
	if !validUUID(tenantID) {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx, roleSelect+` ORDER BY sort_order, name`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("查询角色定义失败: %w", err)
	}
	defer rows.Close()
	out := make([]Role, 0)
	for rows.Next() {
		var r Role
		if err := rows.Scan(&r.ID, &r.TenantID, &r.Name, &r.DisplayName, &r.Description,
			&r.IsSystem, &r.IsDefault, &r.Enabled, &r.SortOrder,
			&r.PermissionCount, &r.UserCount, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读取角色定义失败: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleDefined 判断角色在租户内是否已定义且启用，作为授权写入口的白名单。
func (s *Store) RoleDefined(ctx context.Context, tenantID, name string) (bool, error) {
	if !validUUID(tenantID) || strings.TrimSpace(name) == "" {
		return false, ErrInvalidArgument
	}
	var exists bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM roles
         WHERE tenant_id = $1::uuid AND name = $2 AND enabled AND deleted_at IS NULL)`,
		tenantID, name).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("查询角色定义失败: %w", err)
	}
	return exists, nil
}

// CreateRole 创建租户自定义角色；同名返回 ErrConflict。
func (s *Store) CreateRole(ctx context.Context, tenantID string, in RoleInput, ch Change) (*Role, error) {
	if !validUUID(tenantID) || !validRoleInput(in, true) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启角色创建事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// is_default 唯一索引保证同租户至多一个默认角色：切换前先清空其他默认标记。
	if in.IsDefault {
		if _, err := tx.ExecContext(ctx,
			`UPDATE roles SET is_default = false
             WHERE tenant_id = $1::uuid AND is_default AND deleted_at IS NULL`, tenantID); err != nil {
			return nil, fmt.Errorf("重置默认角色失败: %w", err)
		}
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO roles (tenant_id, name, display_name, description, is_system,
         is_default, enabled, sort_order)
         VALUES ($1::uuid, $2, $3, $4, false, $5, $6, $7)`,
		tenantID, in.Name, in.DisplayName, in.Description, in.IsDefault, in.Enabled, in.SortOrder)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("创建角色失败: %w", err)
	}
	ch.After = in
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交角色创建失败: %w", err)
	}
	return s.findRole(ctx, tenantID, in.Name)
}

// UpdateRole 修改角色元数据；内置角色只允许改显示名、说明、排序与启用状态。
func (s *Store) UpdateRole(ctx context.Context, tenantID, name string, in RoleInput, ch Change) (*Role, error) {
	if !validUUID(tenantID) || strings.TrimSpace(name) == "" || !validRoleInput(in, false) {
		return nil, ErrInvalidArgument
	}
	before, err := s.findRole(ctx, tenantID, name)
	if err != nil {
		return nil, err
	}
	// 内置角色保留 name / is_system，只允许修改展示名、说明、默认标记、启用与排序。
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启角色更新事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if in.IsDefault {
		if _, err := tx.ExecContext(ctx,
			`UPDATE roles SET is_default = false
             WHERE tenant_id = $1::uuid AND name <> $2 AND is_default AND deleted_at IS NULL`,
			tenantID, name); err != nil {
			return nil, fmt.Errorf("重置默认角色失败: %w", err)
		}
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE roles SET display_name = $3, description = $4, is_default = $5,
         enabled = $6, sort_order = $7
         WHERE tenant_id = $1::uuid AND name = $2 AND deleted_at IS NULL`,
		tenantID, name, in.DisplayName, in.Description, in.IsDefault, in.Enabled, in.SortOrder)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("修改角色失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrNotFound
	}
	ch.Before, ch.After = before, in
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交角色更新失败: %w", err)
	}
	return s.findRole(ctx, tenantID, name)
}

// DeleteRole 删除自定义角色；内置角色或仍被引用的角色禁止删除。
func (s *Store) DeleteRole(ctx context.Context, tenantID, name string, ch Change) error {
	if !validUUID(tenantID) || strings.TrimSpace(name) == "" {
		return ErrInvalidArgument
	}
	role, err := s.findRole(ctx, tenantID, name)
	if err != nil {
		return err
	}
	if role.IsSystem {
		return ErrProtectedRole
	}
	if role.UserCount > 0 || role.PermissionCount > 0 {
		return ErrRoleInUse
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启角色删除事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx,
		`DELETE FROM roles WHERE tenant_id = $1::uuid AND name = $2 AND is_system = false`,
		tenantID, name)
	if err != nil {
		return fmt.Errorf("删除角色失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	ch.Before = role
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) findRole(ctx context.Context, tenantID, name string) (*Role, error) {
	var r Role
	err := s.db.QueryRowContext(ctx, roleSelect+` AND name = $2`, tenantID, name).
		Scan(&r.ID, &r.TenantID, &r.Name, &r.DisplayName, &r.Description,
			&r.IsSystem, &r.IsDefault, &r.Enabled, &r.SortOrder,
			&r.PermissionCount, &r.UserCount, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询角色定义失败: %w", err)
	}
	return &r, nil
}

func validRoleInput(in RoleInput, creating bool) bool {
	if creating && !validRoleName(in.Name) {
		return false
	}
	if len(in.DisplayName) > 128 || len(in.Description) > 500 {
		return false
	}
	if in.SortOrder < 0 || in.SortOrder > 100000 {
		return false
	}
	return true
}

func validRoleName(name string) bool {
	if len(name) == 0 || len(name) > 64 {
		return false
	}
	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

const permissionSelect = `SELECT id, object, action, module, label, description,
is_sensitive, enabled, sort_order, in_use, code, updated_at FROM v_permission_catalog`

// ListPermissionCatalog 返回系统级功能点清单（展示顺序稳定）。
func (s *Store) ListPermissionCatalog(ctx context.Context) ([]PermissionPoint, error) {
	rows, err := s.db.QueryContext(ctx,
		permissionSelect+` ORDER BY sort_order, object, action`)
	if err != nil {
		return nil, fmt.Errorf("查询功能清单失败: %w", err)
	}
	defer rows.Close()
	out := make([]PermissionPoint, 0)
	for rows.Next() {
		var p PermissionPoint
		if err := rows.Scan(&p.ID, &p.Object, &p.Action, &p.Module, &p.Label,
			&p.Description, &p.IsSensitive, &p.Enabled, &p.SortOrder, &p.InUse,
			&p.Code, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读取功能点失败: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ResolvePermissionCode 将语义码解析为 path+method；未知码返回 ErrNotFound。
func (s *Store) ResolvePermissionCode(ctx context.Context, code string) (object, action string, err error) {
	code = strings.TrimSpace(code)
	if code == "" || !permissionCodePattern.MatchString(code) {
		return "", "", ErrInvalidArgument
	}
	err = s.db.QueryRowContext(ctx,
		`SELECT object, action FROM permission_catalog WHERE code = $1 AND enabled = true`, code).
		Scan(&object, &action)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("解析语义权限码失败: %w", err)
	}
	return object, action, nil
}

// UpdatePermissionPoint 修改功能点展示设置；object / action 永远不可改。
func (s *Store) UpdatePermissionPoint(ctx context.Context, id int64, in PermissionInput, ch Change) (*PermissionPoint, error) {
	if id <= 0 || len(in.Module) > 64 || len(in.Label) > 128 || len(in.Description) > 500 ||
		in.SortOrder < 0 || in.SortOrder > 100000 {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启功能点设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var before PermissionPoint
	err = tx.QueryRowContext(ctx,
		`SELECT id, object, action, module, label, description, is_sensitive, enabled,
         sort_order, false, updated_at FROM permission_catalog WHERE id = $1 FOR UPDATE`, id).
		Scan(&before.ID, &before.Object, &before.Action, &before.Module, &before.Label,
			&before.Description, &before.IsSensitive, &before.Enabled, &before.SortOrder,
			&before.InUse, &before.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询功能点失败: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE permission_catalog SET module = $2, label = $3, description = $4,
         is_sensitive = $5, enabled = $6, sort_order = $7 WHERE id = $1`,
		id, in.Module, in.Label, in.Description, in.IsSensitive, in.Enabled, in.SortOrder)
	if err != nil {
		return nil, fmt.Errorf("修改功能点失败: %w", err)
	}
	ch.Before, ch.After = before, in
	ch.TargetType, ch.TargetID = "permission", before.Object+"|"+before.Action
	if err := insertAuditTx(ctx, tx, "", ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交功能点设置失败: %w", err)
	}
	return s.findPermission(ctx, id)
}

func (s *Store) findPermission(ctx context.Context, id int64) (*PermissionPoint, error) {
	var p PermissionPoint
	err := s.db.QueryRowContext(ctx, permissionSelect+` WHERE id = $1`, id).
		Scan(&p.ID, &p.Object, &p.Action, &p.Module, &p.Label, &p.Description,
			&p.IsSensitive, &p.Enabled, &p.SortOrder, &p.InUse, &p.Code, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询功能点失败: %w", err)
	}
	return &p, nil
}

const userSettingsSelect = `SELECT user_id, tenant_id, username, display_name, email, phone,
locale, timezone, notes, status, must_change_password, failed_login_attempts,
roles, last_login_at, password_changed_at, created_at, updated_at FROM v_user_settings
WHERE tenant_id = $1 AND user_id = $2`

// CreateUserWithRoles 在一个事务内创建用户、写入详细设置、绑定角色并记录审计。
func (s *Store) CreateUserWithRoles(ctx context.Context, u *user.User, in UserInput,
	roles []string, ch Change) (*UserSettings, error) {
	if u == nil || !validUUID(u.ID) || !validUUID(u.TenantID) ||
		strings.TrimSpace(u.Username) == "" || strings.TrimSpace(u.PasswordHash) == "" ||
		!validUserInput(in) || !validRoleList(roles) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启用户创建事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := assertRolesDefinedTx(ctx, tx, u.TenantID, roles); err != nil {
		return nil, err
	}
	var closedTaken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
SELECT 1 FROM users
WHERE tenant_id = $1::uuid AND status = 'closed'
  AND (
    username = $2
    OR ($3 <> '' AND email <> '' AND lower(email) = lower($3))
  )
)`, u.TenantID, u.Username, strings.TrimSpace(in.Email)).Scan(&closedTaken); err != nil {
		return nil, fmt.Errorf("查询已注销账户失败: %w", err)
	}
	if closedTaken {
		return nil, ErrClosedIdentity
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO users
         (id, tenant_id, username, password_hash, status, display_name, email, phone,
          locale, timezone, notes, must_change_password)
         VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		u.ID, u.TenantID, u.Username, u.PasswordHash, in.Status, in.DisplayName, in.Email,
		in.Phone, in.Locale, in.Timezone, in.Notes, in.MustChangePassword)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("创建用户失败: %w", err)
	}
	if err := replaceUserRolesTx(ctx, tx, u.TenantID, u.ID, roles); err != nil {
		return nil, err
	}
	ch.Before = nil
	ch.After = map[string]any{
		"username": u.Username, "display_name": in.DisplayName, "email": in.Email,
		"status": in.Status, "roles": roles,
	}
	ch.TargetType, ch.TargetID = "user", u.ID
	if err := insertAuditTx(ctx, tx, u.TenantID, ch); err != nil {
		return nil, err
	}
	if len(roles) > 0 {
		if _, err := s.version.BumpTx(ctx, tx); err != nil {
			return nil, err
		}
	}
	created, err := scanUser(tx.QueryRowContext(ctx, userSettingsSelect, u.TenantID, u.ID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交用户创建失败: %w", err)
	}
	return created, nil
}

// GetUser 返回单个用户的完整可配置设置。
func (s *Store) GetUser(ctx context.Context, tenantID, userID string) (*UserSettings, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	u, err := scanUser(s.db.QueryRowContext(ctx, userSettingsSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	return u, nil
}

type rowScanner interface{ Scan(dest ...any) error }

func scanUser(row rowScanner) (*UserSettings, error) {
	var u UserSettings
	var rolesJSON []byte
	var lastLogin, passwordChanged sql.NullTime
	err := row.Scan(&u.ID, &u.TenantID, &u.Username, &u.DisplayName, &u.Email, &u.Phone,
		&u.Locale, &u.Timezone, &u.Notes, &u.Status, &u.MustChangePassword,
		&u.FailedLoginAttempts, &rolesJSON, &lastLogin, &passwordChanged,
		&u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户设置失败: %w", err)
	}
	u.Roles = []string{}
	if len(rolesJSON) > 0 {
		if err := json.Unmarshal(rolesJSON, &u.Roles); err != nil {
			logx.Errorf("解析用户 %s 的角色列表失败，按空角色降级: %v", u.ID, err)
		}
	}
	if u.Roles == nil {
		u.Roles = []string{}
	}
	if lastLogin.Valid {
		t := lastLogin.Time.UTC()
		u.LastLoginAt = &t
	}
	if passwordChanged.Valid {
		t := passwordChanged.Time.UTC()
		u.PasswordChangedAt = &t
	}
	return &u, nil
}

// UpdateUser 在事务内修改用户详细设置，并写入变更前后快照。
func (s *Store) UpdateUser(ctx context.Context, tenantID, userID string, in UserInput, ch Change) (*UserSettings, error) {
	if !validUUID(tenantID) || !validUUID(userID) || !validUserInput(in) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启用户设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTenantUserChangesTx(ctx, tx, tenantID); err != nil {
		return nil, err
	}
	// 视图含聚合不可加 FOR UPDATE：先锁 users 基表行，避免与并发更新互相覆盖。
	var lockedID string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
         FOR UPDATE`, tenantID, userID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("锁定用户行失败: %w", err)
	}
	before, err := scanUser(tx.QueryRowContext(ctx, userSettingsSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE users SET display_name = $3, email = $4, phone = $5, locale = $6,
         timezone = $7, notes = $8, status = $9, must_change_password = $10,
         security_epoch = security_epoch +
           CASE WHEN status = 'active' AND $9 <> 'active' THEN 1 ELSE 0 END
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID, in.DisplayName, in.Email, in.Phone, in.Locale, in.Timezone,
		in.Notes, in.Status, in.MustChangePassword)
	if err != nil {
		return nil, fmt.Errorf("修改用户设置失败: %w", err)
	}
	if before.Status == user.StatusActive && containsRole(before.Roles, "admin") &&
		in.Status != user.StatusActive {
		if err := assertActiveAdminRemainsTx(ctx, tx, tenantID); err != nil {
			return nil, err
		}
	}
	ch.Before, ch.After = before, in
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交用户设置失败: %w", err)
	}
	return s.GetUser(ctx, tenantID, userID)
}

// UpdateUserWithRoles 在一个事务内更新用户设置、替换角色并写一条完整审计快照。
func (s *Store) UpdateUserWithRoles(ctx context.Context, tenantID, userID string,
	in UserInput, roles []string, ch Change) (*UserSettings, error) {
	if !validUUID(tenantID) || !validUUID(userID) || !validUserInput(in) || !validRoleList(roles) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启用户与角色设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTenantUserChangesTx(ctx, tx, tenantID); err != nil {
		return nil, err
	}
	var lockedID string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
         FOR UPDATE`, tenantID, userID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("锁定用户行失败: %w", err)
	}
	before, err := scanUser(tx.QueryRowContext(ctx, userSettingsSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	if err := assertRolesDefinedTx(ctx, tx, tenantID, roles); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE users SET display_name = $3, email = $4, phone = $5, locale = $6,
         timezone = $7, notes = $8, status = $9, must_change_password = $10,
         security_epoch = security_epoch +
           CASE WHEN status = 'active' AND $9 <> 'active' THEN 1 ELSE 0 END
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID, in.DisplayName, in.Email, in.Phone, in.Locale, in.Timezone,
		in.Notes, in.Status, in.MustChangePassword)
	if err != nil {
		return nil, fmt.Errorf("修改用户设置失败: %w", err)
	}
	if err := replaceUserRolesTx(ctx, tx, tenantID, userID, roles); err != nil {
		return nil, err
	}
	if before.Status == user.StatusActive && containsRole(before.Roles, "admin") &&
		(in.Status != user.StatusActive || !containsRole(roles, "admin")) {
		if err := assertActiveAdminRemainsTx(ctx, tx, tenantID); err != nil {
			return nil, err
		}
	}
	ch.Before = before
	ch.After = map[string]any{"settings": in, "roles": roles}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if _, err := s.version.BumpTx(ctx, tx); err != nil {
		return nil, err
	}
	updated, err := scanUser(tx.QueryRowContext(ctx, userSettingsSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交用户与角色设置失败: %w", err)
	}
	return updated, nil
}

// SetPassword 在事务内重置密码哈希并记录审计（不记录明文或哈希）。
func (s *Store) SetPassword(ctx context.Context, tenantID, userID, passwordHash string, ch Change) error {
	if !validUUID(tenantID) || !validUUID(userID) || strings.TrimSpace(passwordHash) == "" {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启密码重置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = $3, password_changed_at = now(),
         must_change_password = false, failed_login_attempts = 0, locked_until = NULL,
         security_epoch = security_epoch + 1
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID, passwordHash)
	if err != nil {
		return fmt.Errorf("重置密码失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	ch.TargetType, ch.TargetID = "user", userID
	ch.Before = map[string]string{"password": "***"}
	ch.After = map[string]string{"password": "***", "password_changed_at": "now()"}
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	return tx.Commit()
}

// SetUserRoles 在单事务内替换某用户的全部角色绑定（g 规则）。
func (s *Store) SetUserRoles(ctx context.Context, tenantID, userID string, roles []string, ch Change) error {
	if !validUUID(tenantID) || !validUUID(userID) || !validRoleList(roles) {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启角色批量设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTenantUserChangesTx(ctx, tx, tenantID); err != nil {
		return err
	}
	active, err := lockUserAndReadActiveTx(ctx, tx, tenantID, userID)
	if err != nil {
		return err
	}
	before, err := currentUserRoles(ctx, tx, tenantID, userID)
	if err != nil {
		return err
	}
	if err := replaceUserRolesTx(ctx, tx, tenantID, userID, roles); err != nil {
		return err
	}
	if active && containsRole(before, "admin") && !containsRole(roles, "admin") {
		if err := assertActiveAdminRemainsTx(ctx, tx, tenantID); err != nil {
			return err
		}
	}
	ch.Before, ch.After = map[string]any{"roles": before}, map[string]any{"roles": roles}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	if _, err := s.version.BumpTx(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func validRoleList(roles []string) bool {
	if len(roles) > 32 {
		return false
	}
	seen := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		if !validRoleName(role) {
			return false
		}
		if _, exists := seen[role]; exists {
			return false
		}
		seen[role] = struct{}{}
	}
	return true
}

// assertRolesDefinedTx 用单条 unnest 查询一次性校验全部角色，避免逐条 SELECT 的 N+1 往返。
func assertRolesDefinedTx(ctx context.Context, tx *sql.Tx, tenantID string, roles []string) error {
	if len(roles) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `
SELECT requested.name FROM unnest($2::text[]) AS requested(name)
WHERE NOT EXISTS (
    SELECT 1 FROM roles r
    WHERE r.tenant_id = $1::uuid AND r.name = requested.name
      AND r.enabled AND r.deleted_at IS NULL
)`, tenantID, db.TextArray(roles))
	if err != nil {
		return fmt.Errorf("校验角色定义失败: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		return ErrInvalidArgument
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("遍历角色校验结果失败: %w", err)
	}
	return nil
}

// replaceUserRolesTx 用单条 unnest INSERT 批量写入角色绑定，往返次数从 2n+1 降为 2。
func replaceUserRolesTx(ctx context.Context, tx *sql.Tx, tenantID, userID string, roles []string) error {
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM casbin_rule WHERE ptype = 'g' AND v0 = $1 AND v2 = $2`,
		userID, tenantID); err != nil {
		return fmt.Errorf("清理角色绑定失败: %w", err)
	}
	if len(roles) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
SELECT 'g', $1, name, $2, '', '', '' FROM unnest($3::text[]) AS name
ON CONFLICT DO NOTHING`, userID, tenantID, db.TextArray(roles)); err != nil {
		return fmt.Errorf("写入角色绑定失败: %w", err)
	}
	return nil
}

// SetRolePermissions 在单事务内替换某角色的全部权限策略（p 规则）。
func (s *Store) SetRolePermissions(ctx context.Context, tenantID, role string,
	policies []PolicyInput, ch Change) error {
	if !validUUID(tenantID) || !validRoleName(role) || len(policies) > 256 {
		return ErrInvalidArgument
	}
	for _, p := range policies {
		if !strings.HasPrefix(p.Object, "/") || len(p.Object) > 256 || len(p.Action) == 0 || len(p.Action) > 32 {
			return ErrInvalidArgument
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启权限批量设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var defined bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM roles
         WHERE tenant_id = $1::uuid AND name = $2 AND deleted_at IS NULL)`,
		tenantID, role).Scan(&defined); err != nil {
		return fmt.Errorf("校验角色定义失败: %w", err)
	}
	if !defined {
		return ErrNotFound
	}
	rows, err := tx.QueryContext(ctx,
		`SELECT v2, v3 FROM casbin_rule WHERE ptype = 'p' AND v0 = $1 AND v1 = $2
         ORDER BY v2, v3`, role, tenantID)
	if err != nil {
		return fmt.Errorf("读取现有权限失败: %w", err)
	}
	before := make([]PolicyInput, 0)
	for rows.Next() {
		var p PolicyInput
		if err := rows.Scan(&p.Object, &p.Action); err != nil {
			_ = rows.Close()
			return fmt.Errorf("读取权限策略失败: %w", err)
		}
		before = append(before, p)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历权限策略失败: %w", err)
	}
	_ = rows.Close()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM casbin_rule WHERE ptype = 'p' AND v0 = $1 AND v1 = $2`,
		role, tenantID); err != nil {
		return fmt.Errorf("清理权限策略失败: %w", err)
	}
	if len(policies) > 0 {
		objects := make([]string, len(policies))
		actions := make([]string, len(policies))
		for i, p := range policies {
			objects[i], actions[i] = p.Object, p.Action
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO casbin_rule (ptype, v0, v1, v2, v3, v4, v5)
SELECT 'p', $1, $2, item.object, item.action, '', ''
FROM unnest($3::text[], $4::text[]) AS item(object, action)
ON CONFLICT DO NOTHING`, role, tenantID, db.TextArray(objects), db.TextArray(actions)); err != nil {
			return fmt.Errorf("写入权限策略失败: %w", err)
		}
	}
	ch.Before, ch.After = map[string]any{"role": role, "policies": before},
		map[string]any{"role": role, "policies": policies}
	ch.TargetType, ch.TargetID = "role", role
	if err := insertAuditTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	if _, err := s.version.BumpTx(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// lockTenantUserChangesTx 串行化同一租户的用户状态与角色变更，避免两个管理员
// 并发撤权时都基于旧快照通过“最后一个管理员”检查。
func lockTenantUserChangesTx(ctx context.Context, tx *sql.Tx, tenantID string) error {
	var lockedID string
	err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM tenants WHERE id = $1::uuid FOR UPDATE`,
		tenantID).Scan(&lockedID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("锁定租户用户变更失败: %w", err)
	}
	return nil
}

func lockUserAndReadActiveTx(ctx context.Context, tx *sql.Tx,
	tenantID, userID string) (bool, error) {
	var active bool
	err := tx.QueryRowContext(ctx,
		`SELECT status = 'active' FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
         FOR UPDATE`,
		tenantID, userID).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, fmt.Errorf("锁定用户行失败: %w", err)
	}
	return active, nil
}

func assertActiveAdminRemainsTx(ctx context.Context, tx *sql.Tx, tenantID string) error {
	var count int
	err := tx.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT u.id)::int
         FROM users u
         JOIN casbin_rule c ON c.ptype = 'g' AND c.v0 = u.id::text
           AND c.v1 = 'admin' AND c.v2 = u.tenant_id::text
         WHERE u.tenant_id = $1::uuid AND u.status = 'active'
           AND u.deleted_at IS NULL`,
		tenantID).Scan(&count)
	if err != nil {
		return fmt.Errorf("统计有效超级管理员失败: %w", err)
	}
	if count == 0 {
		return ErrLastAdmin
	}
	return nil
}

func containsRole(roles []string, target string) bool {
	for _, role := range roles {
		if role == target {
			return true
		}
	}
	return false
}

func currentUserRoles(ctx context.Context, tx *sql.Tx, tenantID, userID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT v1 FROM casbin_rule WHERE ptype = 'g' AND v0 = $1 AND v2 = $2 ORDER BY v1`,
		userID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("读取角色绑定失败: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var role string
		if err := rows.Scan(&role); err != nil {
			return nil, fmt.Errorf("读取角色绑定失败: %w", err)
		}
		out = append(out, role)
	}
	return out, rows.Err()
}

// ListAudit 返回租户内审计记录，支持按动作、目标与操作人过滤；next_cursor 为下一页锚点。
func (s *Store) ListAudit(ctx context.Context, tenantID string, q AuditQuery) ([]AuditEntry, bool, error) {
	if !validUUID(tenantID) {
		return nil, false, ErrInvalidArgument
	}
	limit := q.Limit
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id::text, action, resource, result, reason,
         COALESCE(user_id::text, ''), actor_username, target_type, target_id,
         request_id, created_at
         FROM audit_logs
         WHERE tenant_id = $1::uuid
         AND ($2 = '' OR action = $2)
         AND ($3 = '' OR target_type = $3)
         AND ($4 = '' OR target_id = $4)
         AND ($5 = '' OR user_id::text = $5)
         ORDER BY created_at DESC, id DESC LIMIT $6`,
		tenantID, q.Action, q.TargetType, q.TargetID, q.ActorID, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("查询审计日志失败: %w", err)
	}
	defer rows.Close()
	out := make([]AuditEntry, 0)
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.Action, &e.Resource, &e.Result, &e.Reason,
			&e.ActorID, &e.ActorUsername, &e.TargetType, &e.TargetID, &e.RequestID,
			&e.CreatedAt); err != nil {
			return nil, false, fmt.Errorf("读取审计记录失败: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("遍历审计记录失败: %w", err)
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// insertAuditTx 与业务变更在同一事务写审计；失败必须回滚业务变更。
// tenantOverride 为空时取 ch 所属租户；功能清单是系统级设置，用 ch.ActorTenant 提供租户。
func insertAuditTx(ctx context.Context, tx *sql.Tx, tenantOverride string, ch Change) error {
	tenantID := tenantOverride
	if tenantID == "" {
		tenantID = ch.ActorTenant
	}
	if !validUUID(tenantID) {
		return fmt.Errorf("%w: 审计租户标识必须为 UUID", ErrInvalidArgument)
	}
	before, err := marshalSnapshot(ch.Before)
	if err != nil {
		return err
	}
	after, err := marshalSnapshot(ch.After)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO audit_logs (id, tenant_id, user_id, action, resource, result, reason,
         client_ip, user_agent, request_id, actor_username, target_type, target_id,
         before_data, after_data)
         VALUES (gen_random_uuid(), $1::uuid, NULLIF($2, '')::uuid, $3, $4, 'success', $5,
         NULL::inet, '', $6, $7, $8, $9, $10::jsonb, $11::jsonb)`,
		tenantID, ch.ActorID, ch.Action, ch.Resource, ch.Reason, ch.RequestID,
		ch.ActorUsername, ch.TargetType, ch.TargetID, before, after)
	if err != nil {
		return fmt.Errorf("写入设置变更审计失败: %w", err)
	}
	return nil
}

func marshalSnapshot(value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("序列化变更快照失败: %w", err)
	}
	return string(raw), nil
}

func validUserInput(in UserInput) bool {
	if len(in.DisplayName) > 128 || len(in.Email) > 254 || len(in.Phone) > 32 ||
		len(in.Locale) < 1 || len(in.Locale) > 35 || len(in.Timezone) < 1 ||
		len(in.Timezone) > 64 || len(in.Notes) > 2000 ||
		strings.ContainsAny(in.Email, "\r\n") {
		return false
	}
	switch in.Status {
	case user.StatusActive, user.StatusPending, user.StatusFrozen, user.StatusDisabled,
		user.StatusClosing, user.StatusClosed, user.StatusLocked:
		return true
	default:
		return false
	}
}
