package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrInvalidArgument 表示配置参数不合法。
var ErrInvalidArgument = errors.New("Telegram 配置参数不合法")

// ErrNotReady 表示尚未配置发送所需的令牌或会话。
var ErrNotReady = errors.New("Telegram 尚未配置机器人令牌或会话")

// Settings 是租户级 Telegram 通知配置。
type Settings struct {
	TenantID        string
	Enabled         bool
	TokenEnc        []byte
	ChatID          string
	APIBase         string
	ParseMode       string
	MessageThreadID string
	NotifyLogin     bool
	NotifyUser      bool
	NotifyAuthz     bool
	NotifyLifecycle bool
	NotifyTask      bool
	NotifyFile      bool
	NotifySecurity  bool
	NotifyOther     bool
	IncludeSuccess  bool
	IncludeFailure  bool
	Revision        int64
	UpdatedAt       time.Time
}

// Rule 是按操作动作覆盖的通知开关。
type Rule struct {
	EventKey string `json:"event_key"`
	Label    string `json:"label"`
	Enabled  bool   `json:"enabled"`
}

// DeliveryLog 是一条投递记录。
type DeliveryLog struct {
	ID        string    `json:"id"`
	EventKey  string    `json:"event_key"`
	Status    string    `json:"status"`
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

// SettingsView 是返回给管理端的脱敏配置。
type SettingsView struct {
	Enabled         bool   `json:"enabled"`
	TokenSet        bool   `json:"token_set"`
	TokenMask       string `json:"token_mask"`
	ChatID          string `json:"chat_id"`
	APIBase         string `json:"api_base"`
	ParseMode       string `json:"parse_mode"`
	MessageThreadID string `json:"message_thread_id"`
	NotifyLogin     bool   `json:"notify_login"`
	NotifyUser      bool   `json:"notify_user"`
	NotifyAuthz     bool   `json:"notify_authz"`
	NotifyLifecycle bool   `json:"notify_lifecycle"`
	NotifyTask      bool   `json:"notify_task"`
	NotifyFile      bool   `json:"notify_file"`
	NotifySecurity  bool   `json:"notify_security"`
	NotifyOther     bool   `json:"notify_other"`
	IncludeSuccess  bool   `json:"include_success"`
	IncludeFailure  bool   `json:"include_failure"`
	Revision        int64  `json:"revision"`
	UpdatedAt       string `json:"updated_at"`
}

// SettingsInput 是管理端保存配置的输入。空令牌表示保持原值。
type SettingsInput struct {
	Enabled         *bool  `json:"enabled"`
	BotToken        string `json:"bot_token"`
	ClearToken      bool   `json:"clear_token"`
	ChatID          string `json:"chat_id"`
	APIBase         string `json:"api_base"`
	ParseMode       string `json:"parse_mode"`
	MessageThreadID string `json:"message_thread_id"`
	NotifyLogin     *bool  `json:"notify_login"`
	NotifyUser      *bool  `json:"notify_user"`
	NotifyAuthz     *bool  `json:"notify_authz"`
	NotifyLifecycle *bool  `json:"notify_lifecycle"`
	NotifyTask      *bool  `json:"notify_task"`
	NotifyFile      *bool  `json:"notify_file"`
	NotifySecurity  *bool  `json:"notify_security"`
	NotifyOther     *bool  `json:"notify_other"`
	IncludeSuccess  *bool  `json:"include_success"`
	IncludeFailure  *bool  `json:"include_failure"`
}

var defaultRules = []Rule{
	{EventKey: "auth.login", Label: "登录", Enabled: true},
	{EventKey: "auth.login.lock", Label: "登录锁定", Enabled: true},
	{EventKey: "auth.login.unlock", Label: "解除登录锁定", Enabled: true},
	{EventKey: "user.create", Label: "创建用户", Enabled: true},
	{EventKey: "user.register.submit", Label: "提交注册", Enabled: true},
	{EventKey: "user.register.approve", Label: "通过注册", Enabled: true},
	{EventKey: "user.register.reject", Label: "驳回注册", Enabled: true},
	{EventKey: "authz.role.grant", Label: "绑定角色", Enabled: true},
	{EventKey: "authz.role.revoke", Label: "解除角色", Enabled: true},
	{EventKey: "authz.permission.grant", Label: "授予权限", Enabled: true},
	{EventKey: "authz.permission.revoke", Label: "撤销权限", Enabled: true},
	{EventKey: "authz.deny", Label: "权限拒绝", Enabled: true},
	{EventKey: "task.create", Label: "创建任务", Enabled: true},
	{EventKey: "task.accept", Label: "验收任务", Enabled: true},
	{EventKey: "task.reject", Label: "驳回任务", Enabled: true},
	{EventKey: "task.cancel", Label: "取消任务", Enabled: true},
	{EventKey: "file.upload", Label: "上传文件", Enabled: true},
	{EventKey: "file.delete", Label: "删除文件", Enabled: true},
	{EventKey: "file.restore", Label: "恢复文件", Enabled: true},
}

type store struct {
	db *sql.DB
}

func (s *store) usernameOf(ctx context.Context, tenantID, userID string) string {
	if s == nil || s.db == nil {
		return ""
	}
	var username string
	err := s.db.QueryRowContext(ctx, `SELECT username FROM users WHERE tenant_id = $1::uuid AND id = $2::uuid`, tenantID, userID).Scan(&username)
	if err != nil {
		return ""
	}
	return username
}

func (s *store) ensure(ctx context.Context, tenantID string) error {
	if _, err := uuid.Parse(tenantID); err != nil {
		return ErrInvalidArgument
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO telegram_settings (tenant_id, enabled)
VALUES ($1::uuid, true)
ON CONFLICT (tenant_id) DO NOTHING`, tenantID)
	if err != nil {
		return fmt.Errorf("初始化 Telegram 配置失败: %w", err)
	}
	for _, rule := range defaultRules {
		_, err := s.db.ExecContext(ctx, `
INSERT INTO telegram_notify_rules (tenant_id, event_key, label, enabled)
VALUES ($1::uuid, $2, $3, $4)
ON CONFLICT (tenant_id, event_key) DO NOTHING`, tenantID, rule.EventKey, rule.Label, rule.Enabled)
		if err != nil {
			return fmt.Errorf("初始化 Telegram 操作规则失败: %w", err)
		}
	}
	return nil
}

func (s *store) setTokenIfEmpty(ctx context.Context, tenantID string, enc []byte) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE telegram_settings
SET bot_token_enc = $2, revision = revision + 1, updated_at = now()
WHERE tenant_id = $1::uuid
  AND (bot_token_enc IS NULL OR octet_length(bot_token_enc) = 0)`, tenantID, enc)
	if err != nil {
		return fmt.Errorf("写入 Telegram 默认令牌失败: %w", err)
	}
	return nil
}

func (s *store) setChatIfEmpty(ctx context.Context, tenantID, chatID string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE telegram_settings
SET chat_id = $2, revision = revision + 1, updated_at = now()
WHERE tenant_id = $1::uuid AND chat_id = ''`, tenantID, chatID)
	if err != nil {
		return fmt.Errorf("写入 Telegram 默认会话失败: %w", err)
	}
	return nil
}

func (s *store) load(ctx context.Context, tenantID string) (*Settings, error) {
	if err := s.ensure(ctx, tenantID); err != nil {
		return nil, err
	}
	var item Settings
	var token []byte
	err := s.db.QueryRowContext(ctx, `
SELECT tenant_id::text, enabled, bot_token_enc, chat_id, api_base, parse_mode, message_thread_id,
       notify_login, notify_user, notify_authz, notify_lifecycle, notify_task, notify_file,
       notify_security, notify_other, include_success, include_failure, revision, updated_at
FROM telegram_settings WHERE tenant_id = $1::uuid`, tenantID).Scan(
		&item.TenantID, &item.Enabled, &token, &item.ChatID, &item.APIBase, &item.ParseMode, &item.MessageThreadID,
		&item.NotifyLogin, &item.NotifyUser, &item.NotifyAuthz, &item.NotifyLifecycle, &item.NotifyTask, &item.NotifyFile,
		&item.NotifySecurity, &item.NotifyOther, &item.IncludeSuccess, &item.IncludeFailure, &item.Revision, &item.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("读取 Telegram 配置失败: %w", err)
	}
	item.TokenEnc = token
	return &item, nil
}

func (s *store) revision(ctx context.Context, tenantID string) (int64, error) {
	var rev int64
	err := s.db.QueryRowContext(ctx, `SELECT revision FROM telegram_settings WHERE tenant_id = $1::uuid`, tenantID).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return rev, err
}

func (s *store) revisions(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tenant_id::text, revision FROM telegram_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var id string
		var rev int64
		if err := rows.Scan(&id, &rev); err != nil {
			return nil, err
		}
		out[id] = rev
	}
	return out, rows.Err()
}

func boolOr(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func (s *store) save(ctx context.Context, tenantID, actorID string, in SettingsInput, tokenEnc []byte, keepToken bool) (*Settings, error) {
	current, err := s.load(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	chatID := strings.TrimSpace(in.ChatID)
	apiBase := strings.TrimSpace(in.APIBase)
	if apiBase == "" {
		apiBase = current.APIBase
	}
	parseMode := strings.TrimSpace(in.ParseMode)
	threadID := strings.TrimSpace(in.MessageThreadID)
	if err := validateSettings(chatID, apiBase, parseMode, threadID); err != nil {
		return nil, err
	}
	enc := current.TokenEnc
	if !keepToken {
		enc = tokenEnc
	}
	var updatedBy any
	if actorID != "" {
		if _, err := uuid.Parse(actorID); err != nil {
			return nil, ErrInvalidArgument
		}
		updatedBy = actorID
	}
	_, err = s.db.ExecContext(ctx, `
UPDATE telegram_settings SET
  enabled = $2,
  bot_token_enc = $3,
  chat_id = $4,
  api_base = $5,
  parse_mode = $6,
  message_thread_id = $7,
  notify_login = $8,
  notify_user = $9,
  notify_authz = $10,
  notify_lifecycle = $11,
  notify_task = $12,
  notify_file = $13,
  notify_security = $14,
  notify_other = $15,
  include_success = $16,
  include_failure = $17,
  revision = revision + 1,
  updated_by = $18::uuid,
  updated_at = now()
WHERE tenant_id = $1::uuid`,
		tenantID,
		boolOr(in.Enabled, current.Enabled),
		enc,
		chatID,
		apiBase,
		parseMode,
		threadID,
		boolOr(in.NotifyLogin, current.NotifyLogin),
		boolOr(in.NotifyUser, current.NotifyUser),
		boolOr(in.NotifyAuthz, current.NotifyAuthz),
		boolOr(in.NotifyLifecycle, current.NotifyLifecycle),
		boolOr(in.NotifyTask, current.NotifyTask),
		boolOr(in.NotifyFile, current.NotifyFile),
		boolOr(in.NotifySecurity, current.NotifySecurity),
		boolOr(in.NotifyOther, current.NotifyOther),
		boolOr(in.IncludeSuccess, current.IncludeSuccess),
		boolOr(in.IncludeFailure, current.IncludeFailure),
		updatedBy,
	)
	if err != nil {
		return nil, fmt.Errorf("保存 Telegram 配置失败: %w", err)
	}
	return s.load(ctx, tenantID)
}

func (s *store) listRules(ctx context.Context, tenantID string) ([]Rule, error) {
	if err := s.ensure(ctx, tenantID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT event_key, label, enabled FROM telegram_notify_rules
WHERE tenant_id = $1::uuid ORDER BY event_key`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("读取 Telegram 操作规则失败: %w", err)
	}
	defer rows.Close()
	out := make([]Rule, 0)
	for rows.Next() {
		var item Rule
		if err := rows.Scan(&item.EventKey, &item.Label, &item.Enabled); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *store) saveRules(ctx context.Context, tenantID string, rules []Rule) error {
	if err := s.ensure(ctx, tenantID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, rule := range rules {
		key := strings.TrimSpace(rule.EventKey)
		if key == "" || len(key) > 128 {
			return ErrInvalidArgument
		}
		label := strings.TrimSpace(rule.Label)
		if len(label) > 128 {
			return ErrInvalidArgument
		}
		_, err := tx.ExecContext(ctx, `
INSERT INTO telegram_notify_rules (tenant_id, event_key, label, enabled)
VALUES ($1::uuid, $2, $3, $4)
ON CONFLICT (tenant_id, event_key) DO UPDATE SET
  label = CASE WHEN EXCLUDED.label = '' THEN telegram_notify_rules.label ELSE EXCLUDED.label END,
  enabled = EXCLUDED.enabled,
  updated_at = now()`, tenantID, key, label, rule.Enabled)
		if err != nil {
			return fmt.Errorf("保存 Telegram 操作规则失败: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE telegram_settings SET revision = revision + 1, updated_at = now()
WHERE tenant_id = $1::uuid`, tenantID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *store) ruleEnabled(ctx context.Context, tenantID, eventKey string) (bool, bool, error) {
	var enabled bool
	err := s.db.QueryRowContext(ctx, `
SELECT enabled FROM telegram_notify_rules WHERE tenant_id = $1::uuid AND event_key = $2`,
		tenantID, eventKey).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return enabled, true, nil
}

func (s *store) addLog(ctx context.Context, tenantID, eventKey, status, detail string) {
	if len(detail) > 500 {
		detail = detail[:500]
	}
	_, _ = s.db.ExecContext(ctx, `
INSERT INTO telegram_delivery_logs (tenant_id, event_key, status, detail)
VALUES ($1::uuid, $2, $3, $4)`, tenantID, eventKey, status, detail)
	_, _ = s.db.ExecContext(ctx, `
DELETE FROM telegram_delivery_logs
WHERE tenant_id = $1::uuid AND id NOT IN (
  SELECT id FROM telegram_delivery_logs WHERE tenant_id = $1::uuid
  ORDER BY created_at DESC LIMIT 300
)`, tenantID)
}

func (s *store) listLogs(ctx context.Context, tenantID string, limit int) ([]DeliveryLog, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id::text, event_key, status, detail, created_at
FROM telegram_delivery_logs
WHERE tenant_id = $1::uuid
ORDER BY created_at DESC
LIMIT $2`, tenantID, limit)
	if err != nil {
		return nil, fmt.Errorf("读取 Telegram 投递记录失败: %w", err)
	}
	defer rows.Close()
	out := make([]DeliveryLog, 0)
	for rows.Next() {
		var item DeliveryLog
		if err := rows.Scan(&item.ID, &item.EventKey, &item.Status, &item.Detail, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
