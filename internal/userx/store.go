// store.go 提供用户主体类型、TOTP 与第三方平台身份的事务化读写。
//
// 事实源约定：
//   - 所有用户（平台用户 / 代理 / 客户 / 下游）共用 users 表，subject_type 只是分类维度；
//   - 角色与权限仍只由 casbin_rule 的 g / p 规则决定，本包不复制任何授权事实；
//   - 每个设置变更都在单个事务内完成并写 audit_logs 的 before/after 快照；
//   - TOTP 密钥、恢复码、第三方令牌的明文绝不写入数据库或审计快照。

package userx

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/rbac"
)

// subjectTypes 是用户主体类型的唯一服务端事实源（包内只读，禁止修改）。
// 平台用户与代理 / 客户 / 下游都是同一张 users 表里的用户，不是不同账号体系。
var subjectTypes = []SubjectType{
	{Name: "platform", Label: "平台用户", Description: "平台侧用户；超级管理员、管理员、财务、营运、操作员是它的角色"},
	{Name: "agent", Label: "代理", Description: "代理类型的用户，可设置上级归属"},
	{Name: "customer", Label: "客户", Description: "客户类型的用户，扩展属性记录业务资料"},
	{Name: "downstream", Label: "下游", Description: "下游类型的用户，与其它用户共用管理入口"},
}

// platformRoles 说明平台侧用户可绑定的内置角色（包内只读）。
// 与 authz.BuiltinRoles、sql/07_初始化数据.sql 对齐。
var platformRoles = []string{
	"admin", "manager", "finance", "operations", "operator", "agent", "customer",
}

// SubjectTypes 返回用户主体类型目录的独立副本，避免调用方改写共享配置表。
func SubjectTypes() []SubjectType {
	return append([]SubjectType(nil), subjectTypes...)
}

// PlatformRoles 返回平台内置角色目录的独立副本，避免调用方改写共享配置表。
func PlatformRoles() []string {
	return append([]string(nil), platformRoles...)
}

// SubjectType 描述一种用户主体类型。
type SubjectType struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Provider 是其它平台授权登录的目录项，绝不包含 client_secret 或令牌。
type Provider struct {
	Name                  string `json:"name"`
	DisplayName           string `json:"display_name"`
	Protocol              string `json:"protocol"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	Issuer                string `json:"issuer"`
	Enabled               bool   `json:"enabled"`
	IsSystem              bool   `json:"is_system"`
	SortOrder             int    `json:"sort_order"`
}

// Catalog 是用户扩展设置页的目录数据。
type Catalog struct {
	SubjectTypes  []SubjectType `json:"subject_types"`
	PlatformRoles []string      `json:"platform_roles"`
	Providers     []Provider    `json:"providers"`
}

// UserExtensions 是一个用户的完整扩展视图，不含密码哈希与任何密钥。
type UserExtensions struct {
	UserID              string         `json:"user_id"`
	TenantID            string         `json:"tenant_id"`
	Username            string         `json:"username"`
	DisplayName         string         `json:"display_name"`
	SubjectType         string         `json:"subject_type"`
	ParentUserID        string         `json:"parent_user_id"`
	ExternalRef         string         `json:"external_ref"`
	Profile             map[string]any `json:"profile"`
	ActiveIdentityCount int            `json:"active_identity_count"`
	MFAEnabled          bool           `json:"mfa_enabled"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
}

// ExtensionsInput 是可修改的用户扩展设置。
type ExtensionsInput struct {
	SubjectType  string         `json:"subject_type"`
	ParentUserID string         `json:"parent_user_id"`
	ExternalRef  string         `json:"external_ref"`
	Profile      map[string]any `json:"profile"`
}

// MFAStatus 是谷歌验证码状态，绝不包含密钥密文或挑战票据标识。
type MFAStatus struct {
	UserID   string `json:"user_id"`
	TenantID string `json:"tenant_id"`
	Enabled  bool   `json:"enabled"`
	// HasSecret 表示密钥材料仍在（已绑定或待绑定）。关闭只停用、不删除密钥，
	// 因此 enabled=false 但 has_secret=true 时仍可用验证码重新开启或强制重置。
	HasSecret              bool       `json:"has_secret"`
	HasPending             bool       `json:"has_pending"`
	ConfirmedAt            *time.Time `json:"confirmed_at"`
	LastVerifiedAt         *time.Time `json:"last_verified_at"`
	PendingCreatedAt       *time.Time `json:"pending_created_at"`
	FailedAttempts         int        `json:"failed_attempts"`
	LockedUntil            *time.Time `json:"locked_until"`
	RecoveryCodesRemaining int        `json:"recovery_codes_remaining"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

// TOTPProvision 只在生成时返回一次，包含明文密钥与恢复码。
type TOTPProvision struct {
	Secret          string   `json:"secret"`
	ProvisioningURI string   `json:"provisioning_uri"`
	RecoveryCodes   []string `json:"recovery_codes"`
	Period          int      `json:"period"`
	Digits          int      `json:"digits"`
	ExpiresIn       int      `json:"expires_in"`
}

// ExternalIdentity 是用户与其它平台账号的绑定快照。
type ExternalIdentity struct {
	ID                  string         `json:"id"`
	TenantID            string         `json:"tenant_id"`
	UserID              string         `json:"user_id"`
	Provider            string         `json:"provider"`
	ProviderDisplayName string         `json:"provider_display_name"`
	ProviderProtocol    string         `json:"provider_protocol"`
	ProviderUserID      string         `json:"provider_user_id"`
	ProviderUsername    string         `json:"provider_username"`
	Email               string         `json:"email"`
	DisplayName         string         `json:"display_name"`
	AvatarURL           string         `json:"avatar_url"`
	Profile             map[string]any `json:"profile"`
	Scopes              string         `json:"scopes"`
	HasCredentialRef    bool           `json:"has_credential_ref"`
	TokenExpiresAt      *time.Time     `json:"token_expires_at"`
	LinkedAt            time.Time      `json:"linked_at"`
	LastLoginAt         *time.Time     `json:"last_login_at"`
	Status              string         `json:"status"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
}

// ExternalIdentityInput 是可登记的其它平台账号资料；令牌明文不在契约内。
type ExternalIdentityInput struct {
	Provider         string         `json:"provider"`
	ProviderUserID   string         `json:"provider_user_id"`
	ProviderUsername string         `json:"provider_username"`
	Email            string         `json:"email"`
	DisplayName      string         `json:"display_name"`
	AvatarURL        string         `json:"avatar_url"`
	Profile          map[string]any `json:"profile"`
	Scopes           string         `json:"scopes"`
	CredentialRef    string         `json:"credential_ref"`
	Status           string         `json:"status"`
}

// Store 基于唯一 database/sql 连接池提供用户扩展读写。
type Store struct {
	db     *sql.DB
	cipher *SecretCipher
}

// NewStore 构造用户扩展存储；cipher 为空时密钥相关操作会失败安全。
func NewStore(db *sql.DB, cipher *SecretCipher) *Store {
	return &Store{db: db, cipher: cipher}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func validSubjectType(value string) bool {
	for _, item := range subjectTypes {
		if item.Name == value {
			return true
		}
	}
	return false
}

func marshalMap(value map[string]any) (string, error) {
	if value == nil {
		value = map[string]any{}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("%w: 扩展属性不是合法 JSON", ErrInvalidArgument)
	}
	if len(raw) > 65536 {
		return "", fmt.Errorf("%w: 扩展属性超过 64 KiB", ErrInvalidArgument)
	}
	return string(raw), nil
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

// insertChangeTx 与 rbac 包的审计格式完全一致，但保持本包独立，避免改动已验证的设置存储。
func insertChangeTx(ctx context.Context, tx *sql.Tx, tenantID string, ch rbac.Change) error {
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
		return fmt.Errorf("写入用户扩展变更审计失败: %w", err)
	}
	return nil
}

func assertUserInTx(ctx context.Context, tx *sql.Tx, tenantID, userID string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL)`,
		tenantID, userID).Scan(&exists); err != nil {
		return fmt.Errorf("校验用户失败: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

// Catalog 返回主体类型、平台角色说明与其它平台目录（只读，不含秘密）。
func (s *Store) Catalog(ctx context.Context) (*Catalog, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT name, display_name, protocol, authorization_endpoint, token_endpoint,
         userinfo_endpoint, issuer, enabled, is_system, sort_order
         FROM external_identity_providers ORDER BY sort_order, name`)
	if err != nil {
		return nil, fmt.Errorf("查询其它平台目录失败: %w", err)
	}
	defer rows.Close()
	providers := make([]Provider, 0)
	for rows.Next() {
		var p Provider
		if err := rows.Scan(&p.Name, &p.DisplayName, &p.Protocol, &p.AuthorizationEndpoint,
			&p.TokenEndpoint, &p.UserinfoEndpoint, &p.Issuer, &p.Enabled, &p.IsSystem,
			&p.SortOrder); err != nil {
			return nil, fmt.Errorf("读取其它平台目录失败: %w", err)
		}
		providers = append(providers, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历其它平台目录失败: %w", err)
	}
	return &Catalog{SubjectTypes: SubjectTypes(), PlatformRoles: PlatformRoles(), Providers: providers}, nil
}

const extensionsSelect = `SELECT user_id, tenant_id, username, display_name, subject_type,
parent_user_id, external_ref, profile, active_identity_count::int, mfa_enabled,
created_at, updated_at FROM v_user_extensions WHERE tenant_id = $1 AND user_id = $2`

type rowScanner interface{ Scan(dest ...any) error }

func scanExtensions(row rowScanner) (*UserExtensions, error) {
	var u UserExtensions
	var profileJSON []byte
	err := row.Scan(&u.UserID, &u.TenantID, &u.Username, &u.DisplayName, &u.SubjectType,
		&u.ParentUserID, &u.ExternalRef, &profileJSON, &u.ActiveIdentityCount,
		&u.MFAEnabled, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户扩展失败: %w", err)
	}
	u.Profile = map[string]any{}
	if len(profileJSON) > 0 {
		if err := json.Unmarshal(profileJSON, &u.Profile); err != nil {
			logx.Errorf("解析用户 %s 的扩展属性失败，按空对象降级: %v", u.UserID, err)
		}
	}
	if u.Profile == nil {
		u.Profile = map[string]any{}
	}
	return &u, nil
}

// GetExtensions 返回用户的主体类型与扩展属性。
func (s *Store) GetExtensions(ctx context.Context, tenantID, userID string) (*UserExtensions, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	return scanExtensions(s.db.QueryRowContext(ctx, extensionsSelect, tenantID, userID))
}

// SetExtensions 在事务内修改主体类型、上级归属、外部编号与扩展属性。
func (s *Store) SetExtensions(ctx context.Context, tenantID, userID string,
	in ExtensionsInput, ch rbac.Change) (*UserExtensions, error) {
	if !validUUID(tenantID) || !validUUID(userID) || !validSubjectType(in.SubjectType) ||
		len(in.ExternalRef) > 128 || strings.ContainsAny(in.ExternalRef, "\r\n") {
		return nil, ErrInvalidArgument
	}
	if in.ParentUserID != "" {
		if !validUUID(in.ParentUserID) || in.ParentUserID == userID {
			return nil, ErrInvalidArgument
		}
	}
	profileJSON, err := marshalMap(in.Profile)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启用户扩展事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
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
	if in.ParentUserID != "" {
		var sameTenant bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM users
             WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL)`,
			tenantID, in.ParentUserID).Scan(&sameTenant); err != nil || !sameTenant {
			return nil, fmt.Errorf("%w: 上级用户必须属于同一租户", ErrInvalidArgument)
		}
	}
	before, err := scanExtensions(tx.QueryRowContext(ctx, extensionsSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE users SET subject_type = $3, parent_user_id = NULLIF($4, '')::uuid,
         external_ref = $5, profile = $6::jsonb
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID, in.SubjectType, in.ParentUserID, in.ExternalRef, profileJSON)
	if err != nil {
		return nil, fmt.Errorf("修改用户扩展失败: %w", err)
	}
	// 审计只记录分类与属性键，不复制可能含业务敏感值的 profile 内容。
	ch.Before = map[string]any{"subject_type": before.SubjectType,
		"parent_user_id": before.ParentUserID, "external_ref": before.ExternalRef}
	ch.After = map[string]any{"subject_type": in.SubjectType,
		"parent_user_id": in.ParentUserID, "external_ref": in.ExternalRef,
		"profile_keys": len(in.Profile)}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交用户扩展失败: %w", err)
	}
	return s.GetExtensions(ctx, tenantID, userID)
}

const mfaSelect = `SELECT user_id, tenant_id, enabled, has_secret,
confirmed_at, last_verified_at,
has_pending, pending_created_at, failed_attempts, locked_until,
recovery_codes_remaining::int, created_at, updated_at
FROM v_user_mfa_status WHERE tenant_id = $1 AND user_id = $2`

func scanMFA(row rowScanner) (*MFAStatus, error) {
	var m MFAStatus
	var confirmed, lastVerified, pendingAt, locked sql.NullTime
	err := row.Scan(&m.UserID, &m.TenantID, &m.Enabled, &m.HasSecret,
		&confirmed, &lastVerified,
		&m.HasPending, &pendingAt, &m.FailedAttempts, &locked,
		&m.RecoveryCodesRemaining, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		// 每次返回新对象：调用方会回填 user_id / tenant_id，不能共享全局指针。
		return &MFAStatus{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("查询谷歌验证码状态失败: %w", err)
	}
	m.ConfirmedAt, m.LastVerifiedAt = nullTime(&confirmed), nullTime(&lastVerified)
	m.PendingCreatedAt, m.LockedUntil = nullTime(&pendingAt), nullTime(&locked)
	return &m, nil
}

func nullTime(value *sql.NullTime) *time.Time {
	if value == nil || !value.Valid {
		return nil
	}
	t := value.Time.UTC()
	return &t
}

// GetMFA 返回谷歌验证码状态；尚未生成密钥时返回全零状态而不是 404。
func (s *Store) GetMFA(ctx context.Context, tenantID, userID string) (*MFAStatus, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	if err := assertUserInDB(ctx, s.db, tenantID, userID); err != nil {
		return nil, err
	}
	status, err := scanMFA(s.db.QueryRowContext(ctx, mfaSelect, tenantID, userID))
	if err != nil {
		return nil, err
	}
	status.UserID, status.TenantID = userID, tenantID
	return status, nil
}

func assertUserInDB(ctx context.Context, db *sql.DB, tenantID, userID string) error {
	var exists bool
	if err := db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL)`,
		tenantID, userID).Scan(&exists); err != nil {
		return fmt.Errorf("校验用户失败: %w", err)
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

// GenerateTOTP 生成待绑定密钥与恢复码；明文只在返回值里出现一次。
func (s *Store) GenerateTOTP(ctx context.Context, tenantID, userID, issuer string,
	ch rbac.Change) (*TOTPProvision, error) {
	if !validUUID(tenantID) || !validUUID(userID) || s.cipher == nil {
		return nil, ErrInvalidArgument
	}
	secret, err := GenerateSecret()
	if err != nil {
		return nil, err
	}
	blob, err := s.cipher.Encrypt(secret)
	if err != nil {
		return nil, err
	}
	plainCodes, hashes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	hashesJSON, _ := json.Marshal(hashes)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启 TOTP 生成事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := assertUserInTx(ctx, tx, tenantID, userID); err != nil {
		return nil, err
	}
	var username string
	if err := tx.QueryRowContext(ctx,
		`SELECT username FROM users WHERE id = $1::uuid`, userID).Scan(&username); err != nil {
		return nil, fmt.Errorf("读取用户名失败: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO user_mfa
         (user_id, tenant_id, pending_secret_enc, pending_created_at, recovery_codes)
         VALUES ($1::uuid, $2::uuid, $3, now(), $4::jsonb)
         ON CONFLICT (user_id) DO UPDATE SET
           pending_secret_enc = EXCLUDED.pending_secret_enc,
           pending_created_at = now(),
           recovery_codes = EXCLUDED.recovery_codes,
           failed_attempts = 0,
           locked_until = NULL`,
		userID, tenantID, blob, string(hashesJSON))
	if err != nil {
		return nil, fmt.Errorf("写入待绑定密钥失败: %w", err)
	}
	// 审计绝不写入密钥、恢复码或其摘要。
	ch.Before = map[string]any{"pending": false}
	ch.After = map[string]any{"pending": true, "recovery_codes": RecoveryCodeCount}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交 TOTP 生成失败: %w", err)
	}
	return &TOTPProvision{
		Secret:          secret,
		ProvisioningURI: ProvisioningURI(issuer, username, secret),
		RecoveryCodes:   plainCodes,
		Period:          int(TOTPPeriodSeconds),
		Digits:          TOTPDigits,
		ExpiresIn:       int(PendingTTL / time.Second),
	}, nil
}

type mfaSecretRow struct {
	secret        []byte
	pending       []byte
	pendingAt     sql.NullTime
	enabled       bool
	failed        int
	locked        sql.NullTime
	recoveryJSON  []byte
	challengeJTI  string
	lastLoginStep int64
}

// readMFARow 在 FOR UPDATE 事务内读取密钥材料。totp_secret_enc / pending_secret_enc
// 只保存 AES-256-GCM 密文；密钥密文不完整或被篡改时解密失败并失败安全，绝不把
// 明文密钥、密文或恢复码摘要写入状态结构与审计快照。
func readMFARow(ctx context.Context, tx *sql.Tx, tenantID, userID string) (*mfaSecretRow, error) {
	var row mfaSecretRow
	err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(totp_secret_enc, ''::bytea), COALESCE(pending_secret_enc, ''::bytea),
         pending_created_at, enabled, failed_attempts, locked_until, recovery_codes,
         last_challenge_jti, last_login_step
         FROM user_mfa WHERE user_id = $1::uuid AND tenant_id = $2::uuid FOR UPDATE`,
		userID, tenantID).Scan(&row.secret, &row.pending, &row.pendingAt, &row.enabled,
		&row.failed, &row.locked, &row.recoveryJSON, &row.challengeJTI, &row.lastLoginStep)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取谷歌验证码记录失败: %w", err)
	}
	return &row, nil
}

func (s *Store) bumpFailure(ctx context.Context, tx *sql.Tx, tenantID, userID string, failed int, now time.Time) error {
	next := failed + 1
	lockUntil := any(nil)
	if next >= MaxVerifyAttempts {
		lockUntil = now.Add(VerifyLockDuration).UTC()
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE user_mfa SET failed_attempts = $3,
         locked_until = COALESCE($4::timestamptz, locked_until)
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, next, lockUntil)
	if err != nil {
		return fmt.Errorf("记录验证失败次数失败: %w", err)
	}
	return tx.Commit()
}

func lockedAt(row *mfaSecretRow, now time.Time) bool {
	return row.locked.Valid && row.locked.Time.After(now)
}

// ConfirmTOTP 首次验证：用首个验证码原子确认绑定并开启谷歌验证码。
func (s *Store) ConfirmTOTP(ctx context.Context, tenantID, userID, code string,
	now time.Time, ch rbac.Change) (*MFAStatus, error) {
	if !validUUID(tenantID) || !validUUID(userID) || s.cipher == nil {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启首次验证事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	row, err := readMFARow(ctx, tx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if lockedAt(row, now) {
		return nil, ErrMFALocked
	}
	if len(row.pending) == 0 || !row.pendingAt.Valid ||
		now.Sub(row.pendingAt.Time) > PendingTTL {
		return nil, ErrMFAPendingExpired
	}
	secret, err := s.cipher.Decrypt(row.pending)
	if err != nil {
		return nil, err
	}
	if _, ok := VerifyTOTP(secret, code, now); !ok {
		if err := s.bumpFailure(ctx, tx, tenantID, userID, row.failed, now); err != nil {
			return nil, err
		}
		return nil, ErrInvalidCode
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE user_mfa SET totp_secret_enc = $3, pending_secret_enc = NULL,
         pending_created_at = NULL, enabled = true, confirmed_at = now(),
         last_verified_at = now(), failed_attempts = 0, locked_until = NULL
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, row.pending)
	if err != nil {
		return nil, fmt.Errorf("确认谷歌验证码绑定失败: %w", err)
	}
	ch.Before = map[string]any{"enabled": row.enabled}
	ch.After = map[string]any{"enabled": true, "confirmed": true}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交首次验证失败: %w", err)
	}
	return s.GetMFA(ctx, tenantID, userID)
}

type verifyOutcome struct {
	step         int64
	recoveryJSON []byte
	method       string
}

// verifySecretOrRecovery 校验 TOTP 或恢复码；恢复码命中后返回消耗后的摘要数组。
func (s *Store) verifySecretOrRecovery(row *mfaSecretRow, code, recoveryCode string,
	now time.Time) (*verifyOutcome, error) {
	if s.cipher == nil {
		return nil, ErrInvalidArgument
	}
	if len(row.secret) > 0 {
		secret, err := s.cipher.Decrypt(row.secret)
		if err != nil {
			return nil, err
		}
		if step, ok := VerifyTOTP(secret, code, now); ok {
			return &verifyOutcome{step: step, recoveryJSON: row.recoveryJSON, method: "totp"}, nil
		}
	}
	if strings.TrimSpace(recoveryCode) != "" {
		var hashes []string
		if len(row.recoveryJSON) > 0 {
			if err := json.Unmarshal(row.recoveryJSON, &hashes); err != nil {
				logx.Errorf("解析恢复码哈希失败，按无恢复码降级: %v", err)
			}
		}
		if index, ok := MatchRecoveryCode(recoveryCode, hashes); ok {
			remaining := append(append([]string{}, hashes[:index]...), hashes[index+1:]...)
			encoded, _ := json.Marshal(remaining)
			return &verifyOutcome{recoveryJSON: encoded, method: "recovery_code"}, nil
		}
	}
	return nil, ErrInvalidCode
}

// VerifyMFA 是设置页的「验证」动作：不改变开启状态，只刷新最近验证时间。
func (s *Store) VerifyMFA(ctx context.Context, tenantID, userID, code, recoveryCode string,
	now time.Time, ch rbac.Change) (*MFAStatus, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启验证码校验事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	row, err := readMFARow(ctx, tx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if !row.enabled {
		return nil, ErrMFANotEnabled
	}
	if lockedAt(row, now) {
		return nil, ErrMFALocked
	}
	outcome, err := s.verifySecretOrRecovery(row, code, recoveryCode, now)
	if err != nil {
		// 失败计数只用于风控累加；此处不让它覆盖原始认证错误，事务失败时由外层回滚兜底。
		_ = s.bumpFailure(ctx, tx, tenantID, userID, row.failed, now)
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE user_mfa SET last_verified_at = now(), failed_attempts = 0,
         locked_until = NULL, recovery_codes = $3::jsonb
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, string(outcome.recoveryJSON))
	if err != nil {
		return nil, fmt.Errorf("记录验证结果失败: %w", err)
	}
	ch.Before = map[string]any{"last_verified_at": nil}
	ch.After = map[string]any{"verified": true, "method": outcome.method}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交验证码校验失败: %w", err)
	}
	return s.GetMFA(ctx, tenantID, userID)
}

// SetMFAEnabled 开启或关闭谷歌验证码；两个方向都要求有效的验证码或恢复码。
// 彻底清除密钥请使用 ResetMFA（管理员强制重置，审计单独留痕）。
func (s *Store) SetMFAEnabled(ctx context.Context, tenantID, userID string, enabled bool,
	code, recoveryCode string, now time.Time, ch rbac.Change) (*MFAStatus, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启验证码开关事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	row, err := readMFARow(ctx, tx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if len(row.secret) == 0 {
		return nil, ErrMFANotEnabled
	}
	if lockedAt(row, now) {
		return nil, ErrMFALocked
	}
	outcome, err := s.verifySecretOrRecovery(row, code, recoveryCode, now)
	if err != nil {
		// 失败计数只用于风控累加；此处不让它覆盖原始认证错误，事务失败时由外层回滚兜底。
		_ = s.bumpFailure(ctx, tx, tenantID, userID, row.failed, now)
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE user_mfa SET enabled = $3, failed_attempts = 0, locked_until = NULL,
         recovery_codes = $4::jsonb WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, enabled, string(outcome.recoveryJSON))
	if err != nil {
		return nil, fmt.Errorf("修改谷歌验证码开关失败: %w", err)
	}
	ch.Before = map[string]any{"enabled": row.enabled}
	ch.After = map[string]any{"enabled": enabled, "method": outcome.method}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交验证码开关失败: %w", err)
	}
	return s.GetMFA(ctx, tenantID, userID)
}

// SecurityMaterial 是超级管理员查看任意用户安全凭据的脱敏/受控快照。
// 密码永不返回明文（仅 password_set）；恢复码仅存哈希，需重新签发才有明文。
type SecurityMaterial struct {
	UserID                 string   `json:"user_id"`
	TenantID               string   `json:"tenant_id"`
	PasswordSet            bool     `json:"password_set"`
	MFAEnabled             bool     `json:"mfa_enabled"`
	HasTOTPSecret          bool     `json:"has_totp_secret"`
	TOTPSecret             string   `json:"totp_secret,omitempty"`
	ProvisioningURI        string   `json:"provisioning_uri,omitempty"`
	RecoveryCodesRemaining int      `json:"recovery_codes_remaining"`
	RecoveryCodesNote      string   `json:"recovery_codes_note"`
	RecoveryCodes          []string `json:"recovery_codes,omitempty"`
}

// RevealSecurity 供超级管理员查看安全凭据：可解密谷歌验证密钥；密码与恢复码不可回看。
func (s *Store) RevealSecurity(ctx context.Context, tenantID, userID, issuer string) (*SecurityMaterial, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	if strings.TrimSpace(issuer) == "" {
		issuer = "Aggrelay"
	}
	var passwordHash string
	var username string
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(password_hash, ''), username FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID).Scan(&passwordHash, &username)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("读取用户凭据状态失败: %w", err)
	}
	out := &SecurityMaterial{
		UserID:            userID,
		TenantID:          tenantID,
		PasswordSet:       passwordHash != "",
		RecoveryCodesNote: "恢复码仅存哈希，不可回看；请使用 PUT /api/v1/user-security 重新签发",
	}
	row := &mfaSecretRow{}
	err = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(totp_secret_enc, ''::bytea), COALESCE(pending_secret_enc, ''::bytea),
         enabled, jsonb_array_length(recovery_codes)
         FROM user_mfa WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID).Scan(&row.secret, &row.pending, &out.MFAEnabled, &out.RecoveryCodesRemaining)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取谷歌验证材料失败: %w", err)
	}
	secretBlob := row.secret
	if len(secretBlob) == 0 {
		secretBlob = row.pending
	}
	if len(secretBlob) > 0 {
		out.HasTOTPSecret = true
		plain, decErr := s.cipher.Decrypt(secretBlob)
		if decErr != nil {
			return nil, decErr
		}
		out.TOTPSecret = plain
		out.ProvisioningURI = ProvisioningURI(issuer, username, plain)
	}
	return out, nil
}

// RegenerateRecoveryCodes 重新签发恢复码：旧码立即失效，明文只返回一次。
func (s *Store) RegenerateRecoveryCodes(ctx context.Context, tenantID, userID string, ch rbac.Change) ([]string, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	plain, hashes, err := GenerateRecoveryCodes(RecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(hashes)
	if err != nil {
		return nil, fmt.Errorf("编码恢复码失败: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启恢复码重签事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx,
		`UPDATE user_mfa SET recovery_codes = $3::jsonb, updated_at = NOW()
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("写入恢复码失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET security_epoch = security_epoch + 1
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID); err != nil {
		return nil, fmt.Errorf("重签恢复码后递增安全纪元失败: %w", err)
	}
	ch.Before = map[string]any{"recovery_codes": "hashed"}
	ch.After = map[string]any{"recovery_codes": RecoveryCodeCount, "regenerated": true}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交恢复码重签失败: %w", err)
	}
	return plain, nil
}

// ResetMFA 管理员强制清除密钥、恢复码与绑定状态（设备丢失时的兜底）。
func (s *Store) ResetMFA(ctx context.Context, tenantID, userID string, ch rbac.Change) error {
	if !validUUID(tenantID) || !validUUID(userID) {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启验证码重置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	before, err := scanMFA(tx.QueryRowContext(ctx, mfaSelect, tenantID, userID))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`DELETE FROM user_mfa WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID)
	if err != nil {
		return fmt.Errorf("重置谷歌验证码失败: %w", err)
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE users SET security_epoch = security_epoch + 1
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL`,
		tenantID, userID)
	if err != nil {
		return fmt.Errorf("重置验证码后递增安全纪元失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	ch.Before = map[string]any{"enabled": before.Enabled,
		"recovery_codes_remaining": before.RecoveryCodesRemaining}
	ch.After = map[string]any{"enabled": false, "reset": true}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	return tx.Commit()
}

// MFAEnabled 供登录处理器判断是否需要二步验证。
func (s *Store) MFAEnabled(ctx context.Context, tenantID, userID string) (bool, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return false, ErrInvalidArgument
	}
	var enabled bool
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(
           (SELECT enabled FROM user_mfa WHERE user_id = $2::uuid AND tenant_id = $1::uuid),
           false)`, tenantID, userID).Scan(&enabled)
	if err != nil {
		return false, fmt.Errorf("查询谷歌验证码开启状态失败: %w", err)
	}
	return enabled, nil
}

// VerifyLoginMFA 校验登录二步：票据 jti 一次性消费、TOTP 时间步单调、恢复码用完即焚。
func (s *Store) VerifyLoginMFA(ctx context.Context, tenantID, userID, jti, code,
	recoveryCode string, now time.Time) error {
	if !validUUID(tenantID) || !validUUID(userID) || len(jti) < 8 {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启登录二步事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var userStatus string
	if err := tx.QueryRowContext(ctx,
		`SELECT status FROM users
         WHERE tenant_id = $1::uuid AND id = $2::uuid AND deleted_at IS NULL
         FOR UPDATE`, tenantID, userID).Scan(&userStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserUnavailable
		}
		return fmt.Errorf("锁定登录用户失败: %w", err)
	}
	if userStatus != "active" {
		return ErrUserUnavailable
	}
	row, err := readMFARow(ctx, tx, tenantID, userID)
	if err != nil {
		return err
	}
	if !row.enabled {
		return ErrMFANotEnabled
	}
	var used bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(
            SELECT 1 FROM user_mfa_challenge_jtis
            WHERE user_id = $1::uuid AND jti = $2)`,
		userID, jti).Scan(&used); err != nil {
		return fmt.Errorf("查询挑战票据是否已用失败: %w", err)
	}
	if used || row.challengeJTI == jti {
		return ErrChallengeUsed
	}
	if lockedAt(row, now) {
		return ErrMFALocked
	}
	outcome, err := s.verifySecretOrRecovery(row, code, recoveryCode, now)
	if err != nil {
		// 失败计数只用于风控累加；此处不让它覆盖原始认证错误，事务失败时由外层回滚兜底。
		_ = s.bumpFailure(ctx, tx, tenantID, userID, row.failed, now)
		return err
	}
	if outcome.method == "totp" && outcome.step <= row.lastLoginStep {
		return ErrInvalidCode
	}
	step := outcome.step
	if outcome.method != "totp" {
		step = row.lastLoginStep
	}
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO user_mfa_challenge_jtis (user_id, tenant_id, jti)
         VALUES ($1::uuid, $2::uuid, $3)`,
		userID, tenantID, jti); err != nil {
		return fmt.Errorf("记录已用挑战票据失败: %w", err)
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE user_mfa SET last_challenge_jti = $3, last_login_step = $4,
         last_verified_at = now(), failed_attempts = 0, locked_until = NULL,
         recovery_codes = $5::jsonb
         WHERE user_id = $1::uuid AND tenant_id = $2::uuid`,
		userID, tenantID, jti, step, string(outcome.recoveryJSON))
	if err != nil {
		return fmt.Errorf("记录登录二步验证失败: %w", err)
	}
	return tx.Commit()
}

const identitySelect = `SELECT identity_id, tenant_id, user_id, provider, provider_display_name,
provider_protocol, provider_user_id, provider_username, email, display_name, avatar_url,
profile, scopes, has_credential_ref, token_expires_at, linked_at, last_login_at,
status, created_at, updated_at FROM v_user_external_identities
WHERE tenant_id = $1 AND user_id = $2`

func scanIdentity(row rowScanner) (*ExternalIdentity, error) {
	var e ExternalIdentity
	var profileJSON []byte
	var tokenExpires, lastLogin sql.NullTime
	err := row.Scan(&e.ID, &e.TenantID, &e.UserID, &e.Provider, &e.ProviderDisplayName,
		&e.ProviderProtocol, &e.ProviderUserID, &e.ProviderUsername, &e.Email,
		&e.DisplayName, &e.AvatarURL, &profileJSON, &e.Scopes, &e.HasCredentialRef,
		&tokenExpires, &e.LinkedAt, &lastLogin, &e.Status, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询其它平台账号失败: %w", err)
	}
	e.Profile = map[string]any{}
	if len(profileJSON) > 0 {
		if err := json.Unmarshal(profileJSON, &e.Profile); err != nil {
			logx.Errorf("解析外部身份 %s 的扩展属性失败，按空对象降级: %v", e.ID, err)
		}
	}
	if e.Profile == nil {
		e.Profile = map[string]any{}
	}
	e.TokenExpiresAt, e.LastLoginAt = nullTime(&tokenExpires), nullTime(&lastLogin)
	return &e, nil
}

// ListExternalIdentities 返回用户绑定的其它平台账号（不含令牌）。
func (s *Store) ListExternalIdentities(ctx context.Context, tenantID, userID string) ([]ExternalIdentity, error) {
	if !validUUID(tenantID) || !validUUID(userID) {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx,
		identitySelect+` ORDER BY linked_at DESC, identity_id DESC`, tenantID, userID)
	if err != nil {
		return nil, fmt.Errorf("查询其它平台账号列表失败: %w", err)
	}
	defer rows.Close()
	out := make([]ExternalIdentity, 0)
	for rows.Next() {
		e, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

func (s *Store) findIdentity(ctx context.Context, tx *sql.Tx, tenantID, userID, identityID string) (*ExternalIdentity, error) {
	return scanIdentity(tx.QueryRowContext(ctx,
		identitySelect+` AND identity_id = $3`, tenantID, userID, identityID))
}

func validIdentityInput(in ExternalIdentityInput, creating bool) bool {
	if creating {
		if len(in.Provider) < 1 || len(in.Provider) > 64 || len(in.ProviderUserID) < 1 ||
			len(in.ProviderUserID) > 255 {
			return false
		}
	}
	if len(in.Email) > 254 || strings.ContainsAny(in.Email, "\r\n") ||
		len(in.ProviderUsername) > 128 || len(in.DisplayName) > 128 ||
		len(in.AvatarURL) > 512 || len(in.Scopes) > 512 || len(in.CredentialRef) > 255 ||
		strings.ContainsAny(in.CredentialRef, "\r\n") {
		return false
	}
	if in.Status != "" && in.Status != "active" && in.Status != "revoked" {
		return false
	}
	return true
}

func providerEnabled(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var enabled bool
	err := tx.QueryRowContext(ctx,
		`SELECT enabled FROM external_identity_providers WHERE name = $1`, name).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("查询其它平台登记状态失败: %w", err)
	}
	return enabled, nil
}

// CreateExternalIdentity 登记其它平台的授权登录信息与相关资料快照。
func (s *Store) CreateExternalIdentity(ctx context.Context, tenantID, userID string,
	in ExternalIdentityInput, ch rbac.Change) (*ExternalIdentity, error) {
	if !validUUID(tenantID) || !validUUID(userID) || !validIdentityInput(in, true) {
		return nil, ErrInvalidArgument
	}
	profileJSON, err := marshalMap(in.Profile)
	if err != nil {
		return nil, err
	}
	status := in.Status
	if status == "" {
		status = "active"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启第三方账号登记事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := assertUserInTx(ctx, tx, tenantID, userID); err != nil {
		return nil, err
	}
	enabled, err := providerEnabled(ctx, tx, in.Provider)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrProviderUnknown
	}
	var identityID string
	err = tx.QueryRowContext(ctx,
		`INSERT INTO user_external_identities
         (tenant_id, user_id, provider, provider_user_id, provider_username, email,
          display_name, avatar_url, profile, scopes, credential_ref, status)
         VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, $12)
         RETURNING id::text`,
		tenantID, userID, in.Provider, in.ProviderUserID, in.ProviderUsername, in.Email,
		in.DisplayName, in.AvatarURL, profileJSON, in.Scopes, in.CredentialRef, status,
	).Scan(&identityID)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("登记其它平台账号失败: %w", err)
	}
	ch.Before = nil
	ch.After = map[string]any{"provider": in.Provider,
		"provider_user_id": in.ProviderUserID, "status": status}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交第三方账号登记失败: %w", err)
	}
	return s.findIdentityInDB(ctx, tenantID, userID, identityID)
}

func (s *Store) findIdentityInDB(ctx context.Context, tenantID, userID, identityID string) (*ExternalIdentity, error) {
	return scanIdentity(s.db.QueryRowContext(ctx,
		identitySelect+` AND identity_id = $3`, tenantID, userID, identityID))
}

// UpdateExternalIdentity 修改外部账号资料；provider 与 provider_user_id 不可改，防止身份替换。
func (s *Store) UpdateExternalIdentity(ctx context.Context, tenantID, userID, identityID string,
	in ExternalIdentityInput, ch rbac.Change) (*ExternalIdentity, error) {
	if !validUUID(tenantID) || !validUUID(userID) || !validUUID(identityID) ||
		!validIdentityInput(in, false) {
		return nil, ErrInvalidArgument
	}
	profileJSON, err := marshalMap(in.Profile)
	if err != nil {
		return nil, err
	}
	status := in.Status
	if status == "" {
		status = "active"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开启第三方账号设置事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked string
	if err := tx.QueryRowContext(ctx,
		`SELECT id::text FROM user_external_identities
         WHERE id = $1::uuid AND tenant_id = $2::uuid AND user_id = $3::uuid
           AND deleted_at IS NULL FOR UPDATE`,
		identityID, tenantID, userID).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("锁定其它平台账号失败: %w", err)
	}
	before, err := s.findIdentity(ctx, tx, tenantID, userID, identityID)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE user_external_identities SET provider_username = $4, email = $5,
         display_name = $6, avatar_url = $7, profile = $8::jsonb, scopes = $9,
         credential_ref = $10, status = $11
         WHERE id = $1::uuid AND tenant_id = $2::uuid AND user_id = $3::uuid
           AND deleted_at IS NULL`,
		identityID, tenantID, userID, in.ProviderUsername, in.Email, in.DisplayName,
		in.AvatarURL, profileJSON, in.Scopes, in.CredentialRef, status)
	if err != nil {
		return nil, fmt.Errorf("修改其它平台账号失败: %w", err)
	}
	ch.Before = map[string]any{"provider": before.Provider,
		"provider_user_id": before.ProviderUserID, "status": before.Status}
	ch.After = map[string]any{"provider": before.Provider,
		"provider_user_id": before.ProviderUserID, "status": status}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交第三方账号设置失败: %w", err)
	}
	return s.findIdentityInDB(ctx, tenantID, userID, identityID)
}

// DeleteExternalIdentity 撤销绑定（软删除，保留审计可追溯性）。
func (s *Store) DeleteExternalIdentity(ctx context.Context, tenantID, userID, identityID string,
	ch rbac.Change) error {
	if !validUUID(tenantID) || !validUUID(userID) || !validUUID(identityID) {
		return ErrInvalidArgument
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启第三方账号解绑事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	before, err := s.findIdentity(ctx, tx, tenantID, userID, identityID)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx,
		`UPDATE user_external_identities SET deleted_at = now(), status = 'revoked'
         WHERE id = $1::uuid AND tenant_id = $2::uuid AND user_id = $3::uuid
           AND deleted_at IS NULL`,
		identityID, tenantID, userID)
	if err != nil {
		return fmt.Errorf("撤销其它平台账号绑定失败: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	ch.Before = map[string]any{"provider": before.Provider,
		"provider_user_id": before.ProviderUserID, "status": before.Status}
	ch.After = map[string]any{"revoked": true}
	ch.TargetType, ch.TargetID = "user", userID
	if err := insertChangeTx(ctx, tx, tenantID, ch); err != nil {
		return err
	}
	return tx.Commit()
}
