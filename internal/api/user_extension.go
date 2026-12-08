// Package api 的 user_extension.go 提供「用户扩展设置」的 HTTP 入口。
//
// 领域边界：平台用户与其它类型用户共用同一用户实体，subject_type 只是分类维度；
// 所有端点都由 app.go 的 permitted(object, action) 强制授权，租户只取 JWT 声明；
// 密钥、恢复码与第三方令牌明文绝不出现在响应（生成接口例外，只返回一次）或审计里。
package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/pathvar"

	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/rbac"
	"aggrelay/internal/userx"
)

// ExtensionStore 抽象用户扩展存储，*userx.Store 已实现。
type ExtensionStore interface {
	Catalog(ctx context.Context) (*userx.Catalog, error)
	GetExtensions(ctx context.Context, tenantID, userID string) (*userx.UserExtensions, error)
	SetExtensions(ctx context.Context, tenantID, userID string, in userx.ExtensionsInput, ch rbac.Change) (*userx.UserExtensions, error)
	GetMFA(ctx context.Context, tenantID, userID string) (*userx.MFAStatus, error)
	GenerateTOTP(ctx context.Context, tenantID, userID, issuer string, ch rbac.Change) (*userx.TOTPProvision, error)
	ConfirmTOTP(ctx context.Context, tenantID, userID, code string, now time.Time, ch rbac.Change) (*userx.MFAStatus, error)
	VerifyMFA(ctx context.Context, tenantID, userID, code, recoveryCode string, now time.Time, ch rbac.Change) (*userx.MFAStatus, error)
	SetMFAEnabled(ctx context.Context, tenantID, userID string, enabled bool, code, recoveryCode string, now time.Time, ch rbac.Change) (*userx.MFAStatus, error)
	ResetMFA(ctx context.Context, tenantID, userID string, ch rbac.Change) error
	RevealSecurity(ctx context.Context, tenantID, userID, issuer string) (*userx.SecurityMaterial, error)
	RegenerateRecoveryCodes(ctx context.Context, tenantID, userID string, ch rbac.Change) ([]string, error)
	MFAEnabled(ctx context.Context, tenantID, userID string) (bool, error)
	VerifyLoginMFA(ctx context.Context, tenantID, userID, jti, code, recoveryCode string, now time.Time) error
	ListExternalIdentities(ctx context.Context, tenantID, userID string) ([]userx.ExternalIdentity, error)
	CreateExternalIdentity(ctx context.Context, tenantID, userID string, in userx.ExternalIdentityInput, ch rbac.Change) (*userx.ExternalIdentity, error)
	UpdateExternalIdentity(ctx context.Context, tenantID, userID, identityID string, in userx.ExternalIdentityInput, ch rbac.Change) (*userx.ExternalIdentity, error)
	DeleteExternalIdentity(ctx context.Context, tenantID, userID, identityID string, ch rbac.Change) error
}

// ExtensionHandler 处理用户主体类型、谷歌验证码与其它平台账号设置。
type ExtensionHandler struct {
	store  ExtensionStore
	issuer string
	now    func() time.Time
}

// NewExtensionHandler 构造用户扩展处理器；issuer 用于 otpauth URI 里的发行方名称。
func NewExtensionHandler(store ExtensionStore, issuer string) (*ExtensionHandler, error) {
	if store == nil {
		return nil, errors.New("用户扩展处理器依赖不能为空")
	}
	if strings.TrimSpace(issuer) == "" {
		issuer = "Aggrelay"
	}
	return &ExtensionHandler{store: store, issuer: issuer, now: time.Now}, nil
}

func (h *ExtensionHandler) claims(w http.ResponseWriter, r *http.Request) (*auth.Claims, bool) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return nil, false
	}
	return claims, true
}

func (h *ExtensionHandler) change(r *http.Request, claims *auth.Claims,
	action, resource, reason string) rbac.Change {
	return rbac.Change{
		ActorTenant:   claims.TenantID,
		ActorID:       claims.UserID,
		ActorUsername: claims.Username,
		Action:        action,
		Resource:      resource,
		Reason:        reason,
		RequestID:     httpx.RequestIDFromContext(r.Context()),
		TargetType:    "user",
	}
}

func writeExtensionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, userx.ErrInvalidArgument), errors.Is(err, userx.ErrProviderUnknown):
		writeError(w, http.StatusBadRequest, "invalid_request", "用户扩展设置参数不合法")
	case errors.Is(err, userx.ErrInvalidCode):
		writeError(w, http.StatusBadRequest, "invalid_mfa_code", "验证码或恢复码无效")
	case errors.Is(err, userx.ErrMFALocked):
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "验证尝试过多，请稍后重试")
	case errors.Is(err, userx.ErrMFANotEnabled), errors.Is(err, userx.ErrMFAPendingExpired),
		errors.Is(err, userx.ErrChallengeUsed), errors.Is(err, userx.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "当前状态不允许该操作")
	case errors.Is(err, userx.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "目标不存在")
	default:
		logx.Errorf("用户扩展设置失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

func parseUserPathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(pathvar.Vars(r)["id"]))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "用户标识必须为 UUID")
		return "", false
	}
	return parsed.String(), true
}

func parseIdentityPathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	parsed, err := uuid.Parse(strings.TrimSpace(pathvar.Vars(r)["identity_id"]))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "外部账号标识必须为 UUID")
		return "", false
	}
	return parsed.String(), true
}

// ---------------------------------------------------------------------------
// 目录与用户主体类型
// ---------------------------------------------------------------------------

// Catalog GET /api/v1/user-extensions/catalog
func (h *ExtensionHandler) Catalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.claims(w, r); !ok {
		return
	}
	catalog, err := h.store.Catalog(r.Context())
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, catalog)
}

// GetExtensions GET /api/v1/users/:id/extensions
func (h *ExtensionHandler) GetExtensions(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	item, err := h.store.GetExtensions(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, item)
}

// SetExtensions PUT /api/v1/users/:id/extensions
func (h *ExtensionHandler) SetExtensions(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	var in userx.ExtensionsInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	ch := h.change(r, claims, "admin.user.extensions", "user", "set_subject:"+in.SubjectType)
	item, err := h.store.SetExtensions(r.Context(), claims.TenantID, userID, in, ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, item)
}

// ---------------------------------------------------------------------------
// 谷歌验证码：生成 / 首次验证 / 验证 / 开关 / 重置
// ---------------------------------------------------------------------------

// GetMFA GET /api/v1/users/:id/mfa
func (h *ExtensionHandler) GetMFA(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	status, err := h.store.GetMFA(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, status)
}

// GenerateTOTP POST /api/v1/users/:id/mfa/totp —— 生成待绑定密钥（明文只返回一次）。
func (h *ExtensionHandler) GenerateTOTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.mfa.generate", "mfa", "generate_totp")
	provision, err := h.store.GenerateTOTP(r.Context(), claims.TenantID, userID, h.issuer, ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	writeJSON(w, http.StatusCreated, provision)
}

type mfaCodeRequest struct {
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

func decodeMFACode(w http.ResponseWriter, r *http.Request) (mfaCodeRequest, bool) {
	var in mfaCodeRequest
	if !decodeAdminBody(w, r, &in) {
		return in, false
	}
	in.Code = strings.TrimSpace(in.Code)
	in.RecoveryCode = strings.TrimSpace(in.RecoveryCode)
	if in.Code == "" && in.RecoveryCode == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "请提供验证码或恢复码")
		return in, false
	}
	return in, true
}

// ConfirmTOTP POST /api/v1/users/:id/mfa/totp/confirm —— 首次验证并原子开启。
func (h *ExtensionHandler) ConfirmTOTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	in, ok := decodeMFACode(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.mfa.confirm", "mfa", "confirm_totp")
	status, err := h.store.ConfirmTOTP(r.Context(), claims.TenantID, userID, in.Code, h.now(), ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, status)
}

// VerifyTOTP POST /api/v1/users/:id/mfa/totp/verify —— 日常验证，不改变开启状态。
func (h *ExtensionHandler) VerifyTOTP(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	in, ok := decodeMFACode(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.mfa.verify", "mfa", "verify_totp")
	status, err := h.store.VerifyMFA(r.Context(), claims.TenantID, userID,
		in.Code, in.RecoveryCode, h.now(), ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, status)
}

type mfaEnabledRequest struct {
	Enabled      bool   `json:"enabled"`
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// SetMFAEnabled PUT /api/v1/users/:id/mfa —— 是否开启谷歌验证码，两个方向都要求验证。
func (h *ExtensionHandler) SetMFAEnabled(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	var in mfaEnabledRequest
	if !decodeAdminBody(w, r, &in) {
		return
	}
	in.Code, in.RecoveryCode = strings.TrimSpace(in.Code), strings.TrimSpace(in.RecoveryCode)
	if in.Code == "" && in.RecoveryCode == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "开启或关闭都需要验证码或恢复码")
		return
	}
	ch := h.change(r, claims, "admin.user.mfa.switch", "mfa", "set_enabled")
	status, err := h.store.SetMFAEnabled(r.Context(), claims.TenantID, userID, in.Enabled,
		in.Code, in.RecoveryCode, h.now(), ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, status)
}

// ResetMFA DELETE /api/v1/users/:id/mfa —— 管理员强制清除绑定（设备丢失兜底）。
func (h *ExtensionHandler) ResetMFA(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.mfa.reset", "mfa", "reset_totp")
	if err := h.store.ResetMFA(r.Context(), claims.TenantID, userID, ch); err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// 超级管理员安全凭据：查看密钥 / 重置密码与恢复码 / 清除 MFA
// ---------------------------------------------------------------------------

// GetSecurity GET /api/v1/users/:id/security —— 仅超级管理员策略；密码不可回看。
func (h *ExtensionHandler) GetSecurity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	material, err := h.store.RevealSecurity(r.Context(), claims.TenantID, userID, h.issuer)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	writeJSON(w, http.StatusOK, material)
}

type securityResetRequest struct {
	Action   string `json:"action"`
	Password string `json:"password"`
}

// PutSecurity PUT /api/v1/users/:id/security —— reset_recovery 重新签发恢复码。
// 密码重置仍走 POST /api/v1/users/:id/password（users POST），此处专注重签恢复码。
func (h *ExtensionHandler) PutSecurity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	var in securityResetRequest
	if !decodeAdminBody(w, r, &in) {
		return
	}
	action := strings.TrimSpace(strings.ToLower(in.Action))
	if action == "" {
		action = "reset_recovery"
	}
	if action != "reset_recovery" {
		writeError(w, http.StatusBadRequest, "invalid_request", "action 仅支持 reset_recovery")
		return
	}
	ch := h.change(r, claims, "admin.user.security.recovery", "security", "regenerate_recovery")
	codes, err := h.store.RegenerateRecoveryCodes(r.Context(), claims.TenantID, userID, ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":        userID,
		"recovery_codes": codes,
		"note":           "恢复码明文只返回一次，请立即安全转交用户",
	})
}

// DeleteSecurity DELETE /api/v1/users/:id/security —— 清除谷歌验证与恢复码（同 ResetMFA）。
func (h *ExtensionHandler) DeleteSecurity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.security.reset", "security", "reset_all")
	if err := h.store.ResetMFA(r.Context(), claims.TenantID, userID, ch); err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// 其它平台授权登录信息
// ---------------------------------------------------------------------------

// ListExternalIdentities GET /api/v1/users/:id/external-identities
func (h *ExtensionHandler) ListExternalIdentities(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	items, err := h.store.ListExternalIdentities(r.Context(), claims.TenantID, userID)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// CreateExternalIdentity POST /api/v1/users/:id/external-identities
func (h *ExtensionHandler) CreateExternalIdentity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	var in userx.ExternalIdentityInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	ch := h.change(r, claims, "admin.user.external.create", "external_identity",
		"link_provider:"+in.Provider)
	item, err := h.store.CreateExternalIdentity(r.Context(), claims.TenantID, userID, in, ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusCreated, item)
}

// UpdateExternalIdentity PUT /api/v1/users/:id/external-identities/:identity_id
func (h *ExtensionHandler) UpdateExternalIdentity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	identityID, ok := parseIdentityPathID(w, r)
	if !ok {
		return
	}
	var in userx.ExternalIdentityInput
	if !decodeAdminBody(w, r, &in) {
		return
	}
	ch := h.change(r, claims, "admin.user.external.update", "external_identity",
		"update_identity:"+identityID)
	item, err := h.store.UpdateExternalIdentity(r.Context(), claims.TenantID, userID,
		identityID, in, ch)
	if err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, item)
}

// DeleteExternalIdentity DELETE /api/v1/users/:id/external-identities/:identity_id
func (h *ExtensionHandler) DeleteExternalIdentity(w http.ResponseWriter, r *http.Request) {
	claims, ok := h.claims(w, r)
	if !ok {
		return
	}
	userID, ok := parseUserPathID(w, r)
	if !ok {
		return
	}
	identityID, ok := parseIdentityPathID(w, r)
	if !ok {
		return
	}
	ch := h.change(r, claims, "admin.user.external.revoke", "external_identity",
		"revoke_identity:"+identityID)
	if err := h.store.DeleteExternalIdentity(r.Context(), claims.TenantID, userID,
		identityID, ch); err != nil {
		writeExtensionError(w, err)
		return
	}
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}
