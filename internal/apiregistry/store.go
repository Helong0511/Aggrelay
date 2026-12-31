// Package apiregistry 提供可配置开放 API（固定入口 + HandlerKey 白名单）。
// 禁止根据管理员输入动态执行 Go 代码或转发任意 URL。
package apiregistry

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrNotFound        = errors.New("开放 API 不存在")
	ErrInvalidArgument = errors.New("开放 API 参数不合法")
	ErrDisabled        = errors.New("开放 API 已停用")
	ErrExpired         = errors.New("开放 API 已过期")
	ErrUnauthorized    = errors.New("开放 API 认证失败")
	ErrForbiddenIP     = errors.New("客户端 IP 不在白名单")
	ErrUnknownHandler  = errors.New("未注册的开放 API 处理器")
	ErrRateLimited     = errors.New("开放 API 超出限流")
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,63}$`)

// Endpoint 是可配置接口定义。
type Endpoint struct {
	ID                 string     `json:"id"`
	TenantID           string     `json:"tenant_id"`
	EndpointKey        string     `json:"endpoint_key"`
	Name               string     `json:"name"`
	Method             string     `json:"method"`
	AuthType           string     `json:"auth_type"`
	HandlerKey         string     `json:"handler_key"`
	RateLimitPerMinute int        `json:"rate_limit_per_minute"`
	Enabled            bool       `json:"enabled"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	IPAllowlist        string     `json:"ip_allowlist"`
	Description        string     `json:"description"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// HandlerFunc 处理已通过安全校验的请求。
type HandlerFunc func(w http.ResponseWriter, r *http.Request, ep Endpoint) error

// HandlerRegistry 白名单。
type HandlerRegistry struct {
	handlers map[string]HandlerFunc
}

// NewHandlerRegistry 创建注册表。
func NewHandlerRegistry() *HandlerRegistry {
	return &HandlerRegistry{handlers: make(map[string]HandlerFunc)}
}

// Register 注册处理器。
func (r *HandlerRegistry) Register(key string, fn HandlerFunc) error {
	if !regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,63}$`).MatchString(key) || fn == nil {
		return ErrInvalidArgument
	}
	if _, ok := r.handlers[key]; ok {
		return fmt.Errorf("开放 API 处理器重复: %s", key)
	}
	r.handlers[key] = fn
	return nil
}

// Get 查找。
func (r *HandlerRegistry) Get(key string) (HandlerFunc, bool) {
	fn, ok := r.handlers[key]
	return fn, ok
}

// Store 持久化。
type Store struct {
	db *sql.DB
}

// NewStore 构造。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// List 列出租户下全部端点。
func (s *Store) List(ctx context.Context, tenantID string) ([]Endpoint, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	rows, err := s.db.QueryContext(ctx, endpointSelect+` WHERE tenant_id = $1::uuid ORDER BY endpoint_key`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("查询开放 API 失败: %w", err)
	}
	defer rows.Close()
	return scanEndpoints(rows)
}

const endpointSelect = `
SELECT id::text, tenant_id::text, endpoint_key, name, method, auth_type, handler_key,
       rate_limit_per_minute, enabled, expires_at, ip_allowlist, description, updated_at
FROM api_endpoints`

// GetByKey 按租户+key 查询。
func (s *Store) GetByKey(ctx context.Context, tenantID, endpointKey string) (*Endpoint, error) {
	if _, err := uuid.Parse(tenantID); err != nil || !keyPattern.MatchString(endpointKey) {
		return nil, ErrInvalidArgument
	}
	row := s.db.QueryRowContext(ctx, endpointSelect+` WHERE tenant_id = $1::uuid AND endpoint_key = $2`,
		tenantID, endpointKey)
	ep, err := scanEndpoint(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return ep, err
}

// CreateInput 创建参数。
type CreateInput struct {
	EndpointKey        string `json:"endpoint_key"`
	Name               string `json:"name"`
	Method             string `json:"method"`
	AuthType           string `json:"auth_type"`
	HandlerKey         string `json:"handler_key"`
	RateLimitPerMinute int    `json:"rate_limit_per_minute"`
	Enabled            bool   `json:"enabled"`
	IPAllowlist        string `json:"ip_allowlist"`
	Description        string `json:"description"`
}

// Create 创建端点定义。
func (s *Store) Create(ctx context.Context, tenantID string, in CreateInput) (*Endpoint, error) {
	if _, err := uuid.Parse(tenantID); err != nil {
		return nil, ErrInvalidArgument
	}
	if err := validateCreate(&in); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO api_endpoints (
  id, tenant_id, endpoint_key, name, method, auth_type, handler_key,
  rate_limit_per_minute, enabled, ip_allowlist, description
) VALUES (
  $1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11
)`, id, tenantID, in.EndpointKey, in.Name, in.Method, in.AuthType, in.HandlerKey,
		in.RateLimitPerMinute, in.Enabled, strings.TrimSpace(in.IPAllowlist), strings.TrimSpace(in.Description))
	if err != nil {
		return nil, fmt.Errorf("创建开放 API 失败: %w", err)
	}
	return s.GetByKey(ctx, tenantID, in.EndpointKey)
}

// Update 更新端点。
func (s *Store) Update(ctx context.Context, tenantID, endpointKey string, in CreateInput) (*Endpoint, error) {
	if _, err := s.GetByKey(ctx, tenantID, endpointKey); err != nil {
		return nil, err
	}
	in.EndpointKey = endpointKey
	if err := validateCreate(&in); err != nil {
		return nil, err
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE api_endpoints SET
  name = $3, method = $4, auth_type = $5, handler_key = $6,
  rate_limit_per_minute = $7, enabled = $8, ip_allowlist = $9, description = $10, updated_at = now()
WHERE tenant_id = $1::uuid AND endpoint_key = $2`,
		tenantID, endpointKey, in.Name, in.Method, in.AuthType, in.HandlerKey,
		in.RateLimitPerMinute, in.Enabled, strings.TrimSpace(in.IPAllowlist), strings.TrimSpace(in.Description))
	if err != nil {
		return nil, fmt.Errorf("更新开放 API 失败: %w", err)
	}
	return s.GetByKey(ctx, tenantID, endpointKey)
}

// Delete 删除端点。
func (s *Store) Delete(ctx context.Context, tenantID, endpointKey string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM api_endpoints WHERE tenant_id = $1::uuid AND endpoint_key = $2`,
		tenantID, endpointKey)
	if err != nil {
		return fmt.Errorf("删除开放 API 失败: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// IssueKey 为端点签发 API Key，返回明文 secret（仅一次）与 key_id。
// ownerUserID 可空；非空时绑定归属平台用户，便于生命周期收紧时联动吊销。
func (s *Store) IssueKey(ctx context.Context, tenantID, endpointKey, ownerUserID string) (keyID, secret string, err error) {
	ownerUserID = strings.TrimSpace(ownerUserID)
	if ownerUserID != "" {
		if _, parseErr := uuid.Parse(ownerUserID); parseErr != nil {
			return "", "", ErrInvalidArgument
		}
	}
	ep, err := s.GetByKey(ctx, tenantID, endpointKey)
	if err != nil {
		return "", "", err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	secret = hex.EncodeToString(raw)
	keyID = "ak_" + hex.EncodeToString(raw[:8])
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return "", "", err
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO api_endpoint_keys (tenant_id, endpoint_id, key_id, secret_hash, owner_user_id)
VALUES ($1::uuid, $2::uuid, $3, $4, NULLIF($5, '')::uuid)`,
		tenantID, ep.ID, keyID, string(hash), ownerUserID)
	if err != nil {
		return "", "", fmt.Errorf("签发 API Key 失败: %w", err)
	}
	return keyID, secret, nil
}

// RevokeKeysForUser 吊销归属指定用户的全部活跃开放 API Key。
// 无归属（owner_user_id IS NULL）的租户级密钥不受影响。
func (s *Store) RevokeKeysForUser(ctx context.Context, tenantID, userID string) (int64, error) {
	if s == nil || s.db == nil {
		return 0, ErrInvalidArgument
	}
	if _, err := uuid.Parse(tenantID); err != nil {
		return 0, ErrInvalidArgument
	}
	if _, err := uuid.Parse(userID); err != nil {
		return 0, ErrInvalidArgument
	}
	result, err := s.db.ExecContext(ctx, `
UPDATE api_endpoint_keys
SET status = 'revoked'
WHERE tenant_id = $1::uuid
  AND owner_user_id = $2::uuid
  AND status = 'active'`, tenantID, userID)
	if err != nil {
		return 0, fmt.Errorf("吊销用户开放 API Key 失败: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取开放 API Key 吊销结果失败: %w", err)
	}
	return affected, nil
}

// VerifyAPIKey 校验 Key。
func (s *Store) VerifyAPIKey(ctx context.Context, keyID, secret string) (*Endpoint, error) {
	var (
		endpointID string
		tenantID   string
		hash       string
		status     string
		expires    sql.NullTime
	)
	var ownerUserID sql.NullString
	var ownerStatus sql.NullString
	err := s.db.QueryRowContext(ctx, `
SELECT k.endpoint_id::text, k.tenant_id::text, k.secret_hash, k.status, k.expires_at,
       k.owner_user_id::text, u.status
FROM api_endpoint_keys k
LEFT JOIN users u
  ON u.id = k.owner_user_id
 AND u.tenant_id = k.tenant_id
 AND u.deleted_at IS NULL
WHERE k.key_id = $1`, keyID).
		Scan(&endpointID, &tenantID, &hash, &status, &expires, &ownerUserID, &ownerStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if status != "active" || (expires.Valid && !time.Now().Before(expires.Time)) {
		return nil, ErrUnauthorized
	}
	// 绑定了归属用户时，仅 active 可调用；用户缺失/软删/非 active 一律拒绝。
	if ownerUserID.Valid && strings.TrimSpace(ownerUserID.String) != "" {
		if !ownerStatus.Valid || ownerStatus.String != "active" {
			return nil, ErrUnauthorized
		}
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(secret)) != nil {
		return nil, ErrUnauthorized
	}
	// 最后使用时间仅用于运维统计，写库失败不阻断已通过认证的调用，但需告警。
	if _, err := s.db.ExecContext(ctx, `UPDATE api_endpoint_keys SET last_used_at = now() WHERE key_id = $1`, keyID); err != nil {
		logx.WithContext(ctx).Errorf("更新开放 API 密钥使用时间失败: %v", err)
	}
	row := s.db.QueryRowContext(ctx, endpointSelect+` WHERE id = $1::uuid`, endpointID)
	return scanEndpoint(row)
}

// VerifyHMAC 校验 HMAC-SHA256(hex) 签名；签名串 = timestamp + "." + body。
func VerifyHMAC(secret string, timestamp, body, signature string, skew time.Duration) error {
	ts, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return ErrUnauthorized
	}
	now := time.Now().UTC()
	if ts.Before(now.Add(-skew)) || ts.After(now.Add(skew)) {
		return ErrUnauthorized
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "." + body))
	expected := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(signature)), []byte(strings.ToLower(expected))) != 1 {
		return ErrUnauthorized
	}
	return nil
}

// AssertCallable 检查启用、过期、IP。
func AssertCallable(ep *Endpoint, clientIP string, now time.Time) error {
	if ep == nil {
		return ErrNotFound
	}
	if !ep.Enabled {
		return ErrDisabled
	}
	if ep.ExpiresAt != nil && !now.Before(*ep.ExpiresAt) {
		return ErrExpired
	}
	if err := checkIPAllowlist(ep.IPAllowlist, clientIP); err != nil {
		return err
	}
	return nil
}

// LogRequest 写入请求日志。
func (s *Store) LogRequest(ctx context.Context, tenantID, endpointID, requestID, clientIP, result, reason string, status int) {
	// 请求日志为旁路审计，失败不影响已完成的开放 API 响应，但需告警。
	if _, err := s.db.ExecContext(ctx, `
INSERT INTO api_endpoint_request_logs (tenant_id, endpoint_id, request_id, client_ip, status_code, result, reason)
VALUES ($1::uuid, $2::uuid, $3, NULLIF($4, '')::inet, $5, $6, $7)`,
		tenantID, endpointID, truncate(requestID, 128), clientIP, status, result, truncate(reason, 500)); err != nil {
		logx.WithContext(ctx).Errorf("写入开放 API 请求日志失败: %v", err)
	}
}

func validateCreate(in *CreateInput) error {
	if in == nil || !keyPattern.MatchString(in.EndpointKey) {
		return ErrInvalidArgument
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 128 {
		return ErrInvalidArgument
	}
	switch in.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return ErrInvalidArgument
	}
	switch in.AuthType {
	case "api_key", "hmac", "none":
	default:
		return ErrInvalidArgument
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9_.-]{1,63}$`).MatchString(in.HandlerKey) {
		return ErrInvalidArgument
	}
	if in.RateLimitPerMinute <= 0 {
		in.RateLimitPerMinute = 60
	}
	if in.RateLimitPerMinute > 100000 {
		return ErrInvalidArgument
	}
	return nil
}

func checkIPAllowlist(list, clientIP string) error {
	list = strings.TrimSpace(list)
	if list == "" {
		return nil
	}
	ip := net.ParseIP(clientIP)
	if ip == nil {
		return ErrForbiddenIP
	}
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			_, cidr, err := net.ParseCIDR(part)
			if err == nil && cidr.Contains(ip) {
				return nil
			}
			continue
		}
		if net.ParseIP(part) != nil && part == clientIP {
			return nil
		}
	}
	return ErrForbiddenIP
}

type scanner interface {
	Scan(dest ...any) error
}

func scanEndpoint(row scanner) (*Endpoint, error) {
	var ep Endpoint
	var expires sql.NullTime
	err := row.Scan(&ep.ID, &ep.TenantID, &ep.EndpointKey, &ep.Name, &ep.Method, &ep.AuthType,
		&ep.HandlerKey, &ep.RateLimitPerMinute, &ep.Enabled, &expires, &ep.IPAllowlist,
		&ep.Description, &ep.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if expires.Valid {
		t := expires.Time
		ep.ExpiresAt = &t
	}
	return &ep, nil
}

func scanEndpoints(rows *sql.Rows) ([]Endpoint, error) {
	var out []Endpoint
	for rows.Next() {
		ep, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ep)
	}
	return out, rows.Err()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
