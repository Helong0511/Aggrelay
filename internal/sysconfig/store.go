// Package sysconfig 提供租户级普通系统配置（不含密钥类敏感配置）。
package sysconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrNotFound 表示配置不存在。
	ErrNotFound = errors.New("配置不存在")
	// ErrInvalidArgument 表示参数非法。
	ErrInvalidArgument = errors.New("配置参数不合法")
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_.]{1,63}$`)

// Setting 是一条普通系统配置。
type Setting struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Key          string    `json:"key"`
	Value        string    `json:"value"`
	ValueType    string    `json:"value_type"`
	Description  string    `json:"description"`
	IsPublic     bool      `json:"is_public"`
	UpdatedBy    string    `json:"updated_by,omitempty"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Store 抽象系统配置读写。
type Store struct {
	db *sql.DB
}

// NewStore 构造存储。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// List 返回租户全部配置；publicOnly 时仅返回 is_public。
func (s *Store) List(ctx context.Context, tenantID string, publicOnly bool) ([]Setting, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id::text, tenant_id::text, setting_key, setting_value, value_type, description,
       is_public, COALESCE(updated_by::text, ''), updated_at
FROM system_settings
WHERE tenant_id = $1::uuid AND ($2 = false OR is_public = true)
ORDER BY setting_key`, tenantID, publicOnly)
	if err != nil {
		return nil, fmt.Errorf("查询系统配置失败: %w", err)
	}
	defer rows.Close()
	var out []Setting
	for rows.Next() {
		var item Setting
		if err := rows.Scan(&item.ID, &item.TenantID, &item.Key, &item.Value, &item.ValueType,
			&item.Description, &item.IsPublic, &item.UpdatedBy, &item.UpdatedAt); err != nil {
			return nil, fmt.Errorf("读取系统配置失败: %w", err)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertInput 是写入输入。
type UpsertInput struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	ValueType   string `json:"value_type"`
	Description string `json:"description"`
	IsPublic    *bool  `json:"is_public"`
}

// Upsert 写入或更新一条配置；禁止密钥类键名。
func (s *Store) Upsert(ctx context.Context, tenantID, actorID string, in UpsertInput) (*Setting, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	key := strings.TrimSpace(in.Key)
	if !keyPattern.MatchString(key) || isForbiddenKey(key) {
		return nil, ErrInvalidArgument
	}
	valueType := strings.TrimSpace(in.ValueType)
	if valueType == "" {
		valueType = "string"
	}
	switch valueType {
	case "string", "number", "boolean", "json":
	default:
		return nil, ErrInvalidArgument
	}
	value := in.Value
	if len(value) > 8192 {
		return nil, ErrInvalidArgument
	}
	if err := validateTypedValue(valueType, value); err != nil {
		return nil, err
	}
	isPublic := false
	if in.IsPublic != nil {
		isPublic = *in.IsPublic
	}
	var updatedBy any
	if actorID != "" {
		if _, err := uuid.Parse(actorID); err != nil {
			return nil, ErrInvalidArgument
		}
		updatedBy = actorID
	}
	desc := strings.TrimSpace(in.Description)
	if len(desc) > 500 {
		return nil, ErrInvalidArgument
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO system_settings (tenant_id, setting_key, setting_value, value_type, description, is_public, updated_by)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7::uuid)
ON CONFLICT (tenant_id, setting_key) DO UPDATE SET
  setting_value = EXCLUDED.setting_value,
  value_type = EXCLUDED.value_type,
  description = CASE WHEN EXCLUDED.description = '' THEN system_settings.description ELSE EXCLUDED.description END,
  is_public = EXCLUDED.is_public,
  updated_by = EXCLUDED.updated_by,
  updated_at = now()`,
		tenantID, key, value, valueType, desc, isPublic, updatedBy)
	if err != nil {
		return nil, fmt.Errorf("保存系统配置失败: %w", err)
	}
	return s.get(ctx, tenantID, key)
}

func (s *Store) get(ctx context.Context, tenantID, key string) (*Setting, error) {
	var item Setting
	err := s.db.QueryRowContext(ctx, `
SELECT id::text, tenant_id::text, setting_key, setting_value, value_type, description,
       is_public, COALESCE(updated_by::text, ''), updated_at
FROM system_settings WHERE tenant_id = $1::uuid AND setting_key = $2`, tenantID, key).
		Scan(&item.ID, &item.TenantID, &item.Key, &item.Value, &item.ValueType,
			&item.Description, &item.IsPublic, &item.UpdatedBy, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("查询系统配置失败: %w", err)
	}
	return &item, nil
}

func isForbiddenKey(key string) bool {
	lower := strings.ToLower(key)
	forbidden := []string{"password", "secret", "token", "private_key", "api_key", "jwt"}
	for _, f := range forbidden {
		if strings.Contains(lower, f) {
			return true
		}
	}
	return false
}

func validateTypedValue(valueType, value string) error {
	switch valueType {
	case "number":
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return ErrInvalidArgument
		}
	case "boolean":
		if value != "true" && value != "false" {
			return ErrInvalidArgument
		}
	case "json":
		if value != "" && !(strings.HasPrefix(value, "{") || strings.HasPrefix(value, "[")) {
			return ErrInvalidArgument
		}
	}
	return nil
}
