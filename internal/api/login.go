// Package api 提供 HTTP 业务处理器。
package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/tenant"
	"aggrelay/internal/user"
	"aggrelay/internal/userx"
)

const (
	maxLoginBodyBytes  = 4096
	maxPasswordLength  = 1024
	dummyPasswordValue = "aggrelay-dummy-password-for-timing"
)

// TokenIssuer 抽象访问令牌签发。
type TokenIssuer interface {
	Issue(tenantID, userID string, now time.Time) (string, error)
}

// TenantResolver 抽象组织标识、组织代码与默认组织解析。
type TenantResolver interface {
	GetByID(ctx context.Context, id string) (*tenant.Tenant, error)
	GetBySlug(ctx context.Context, slug string) (*tenant.Tenant, error)
	Default(ctx context.Context) (*tenant.Tenant, error)
}

// LoginStore 抽象登录所需的用户查询。
type LoginStore interface {
	FindByUsername(ctx context.Context, tenantID, username string) (*user.User, error)
}

// MFAStateReader 判断用户是否开启了谷歌验证码；未注入时登录保持原有单步行为。
type MFAStateReader interface {
	MFAEnabled(ctx context.Context, tenantID, userID string) (bool, error)
}

// ChallengeTicketIssuer 签发登录二步的短期挑战票据。
type ChallengeTicketIssuer interface {
	Issue(tenantID, userID, username string) (string, error)
}

// LoginHandler 处理租户内用户名密码登录。
type LoginHandler struct {
	store     LoginStore
	tenants   TenantResolver
	issuer    TokenIssuer
	audit     audit.Recorder
	ttl       time.Duration
	dummyHash string
	now       func() time.Time
	mfa       MFAStateReader
	tickets   ChallengeTicketIssuer
}

// WithTenantResolver 注入组织解析器，使登录可以仅凭用户名密码完成。
func (h *LoginHandler) WithTenantResolver(resolver TenantResolver) *LoginHandler {
	h.tenants = resolver
	return h
}

// WithMFA 注入谷歌验证码状态读取与挑战票据签发；两者必须同时提供才启用二步登录。
// 该注入是可选的：未接入用户扩展存储的平台（或未运行的测试替身）保持原有单步登录。
func (h *LoginHandler) WithMFA(reader MFAStateReader, tickets ChallengeTicketIssuer) *LoginHandler {
	h.mfa, h.tickets = reader, tickets
	return h
}

// NewLoginHandler 构造登录处理器。dummyHash 用于用户不存在时保持近似校验耗时。
// recorder 为空时不写审计。
func NewLoginHandler(store LoginStore, issuer TokenIssuer, ttl time.Duration,
	recorder audit.Recorder) (*LoginHandler, error) {
	if store == nil || issuer == nil {
		return nil, errors.New("登录处理器依赖不能为空")
	}
	if ttl <= 0 {
		return nil, errors.New("访问令牌有效期必须大于 0")
	}
	dummyHash, err := auth.HashPassword(dummyPasswordValue)
	if err != nil {
		return nil, err
	}
	return &LoginHandler{
		store:     store,
		issuer:    issuer,
		audit:     recorder,
		ttl:       ttl,
		dummyHash: dummyHash,
		now:       time.Now,
	}, nil
}

type loginRequest struct {
	TenantID   string `json:"tenant_id"`
	TenantSlug string `json:"tenant_slug"`
	Username   string `json:"username"`
	Password   string `json:"password"`
}

type loginResponse struct {
	Token     string `json:"token"`
	TokenType string `json:"token_type"`
	ExpiresIn int64  `json:"expires_in"`
	Username  string `json:"username"`
}

// mfaRequiredResponse 是密码正确但还需谷歌验证码时的 202 响应，绝不含访问令牌。
type mfaRequiredResponse struct {
	MFARequired    bool     `json:"mfa_required"`
	ChallengeToken string   `json:"challenge_token"`
	TokenType      string   `json:"token_type"`
	ExpiresIn      int64    `json:"expires_in"`
	Methods        []string `json:"methods"`
}

// Login 校验凭据并签发访问令牌。任何凭据失败都返回同一消息，避免用户枚举。
func (h *LoginHandler) Login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)

	var req loginRequest
	if err := httpx.DecodeBody(w, r, maxLoginBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}

	tenantID, err := h.resolveTenant(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, errTenantRequired):
			writeError(w, http.StatusBadRequest, "invalid_request", "tenant_id 必须为 UUID，或提供 tenant_slug")
			return
		case errors.Is(err, tenant.ErrAmbiguous):
			writeError(w, http.StatusBadRequest, "invalid_request", "存在多个可用组织，请提供组织代码")
			return
		case errors.Is(err, tenant.ErrNotFound):
			h.reject(w, r, "")
			return
		default:
			logx.WithContext(r.Context()).Errorf("解析登录组织失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
	}
	username, ok := user.NormalizeUsername(req.Username)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"用户名必须为 3..128 字节，且仅含小写字母、数字、点、下划线或连字符")
		return
	}
	if req.Password == "" || len(req.Password) > maxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request", "密码不能为空且不超过 1024 字节")
		return
	}

	u, err := h.store.FindByUsername(r.Context(), tenantID, username)
	if errors.Is(err, user.ErrNotFound) {
		// 用户不存在时仍执行一次哈希校验，降低通过响应时间枚举用户的可能。
		_, _ = auth.VerifyPassword(h.dummyHash, req.Password)
		h.reject(w, r, tenantID)
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录查询用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	matched, err := auth.VerifyPassword(u.PasswordHash, req.Password)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录校验密码失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !matched || !u.Active() {
		h.reject(w, r, tenantID)
		return
	}

	// 密码校验与令牌签发之间用户状态可能被管理员修改。签发前重新读取主库事实，
	// 并使用最新用户标识与 MFA 状态决定后续路径，避免 TOCTOU 绕过停用或二步验证。
	fresh, err := h.store.FindByUsername(r.Context(), tenantID, username)
	if errors.Is(err, user.ErrNotFound) || (err == nil && (fresh == nil || !fresh.Active())) {
		h.reject(w, r, tenantID)
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("签发前复核用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	u = fresh

	// 开启谷歌验证码的用户必须完成第二步：此处只签发短期挑战票据，
	// 不签发访问令牌，避免 MFA 形同虚设。
	if h.mfa != nil && h.tickets != nil {
		enabled, err := h.mfa.MFAEnabled(r.Context(), u.TenantID, u.ID)
		if err != nil {
			logx.WithContext(r.Context()).Errorf("查询谷歌验证码状态失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		if enabled {
			ticket, err := h.tickets.Issue(u.TenantID, u.ID, u.Username)
			if err != nil {
				logx.WithContext(r.Context()).Errorf("签发登录挑战票据失败: %v", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
				return
			}
			h.record(r, u.TenantID, u.ID, audit.ResultSuccess, "mfa_required")
			w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
			writeJSON(w, http.StatusAccepted, mfaRequiredResponse{
				MFARequired:    true,
				ChallengeToken: ticket,
				TokenType:      "mfa_challenge",
				ExpiresIn:      int64(userx.ChallengeTTL / time.Second),
				Methods:        []string{"totp", "recovery_code"},
			})
			return
		}
	}

	token, err := h.issueToken(u)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录签发令牌失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}

	h.record(r, u.TenantID, u.ID, audit.ResultSuccess, "")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, loginResponse{
		Token:     token,
		TokenType: "Bearer",
		ExpiresIn: int64(h.ttl / time.Second),
		Username:  u.Username,
	})
}

// errTenantRequired 表示既未提供租户标识，也没有可用的组织解析器。
var errTenantRequired = errors.New("缺少组织标识")

// resolveTenant 解析登录目标租户：优先使用显式 UUID（须为启用中的组织），其次组织代码，最后唯一默认组织。
func (h *LoginHandler) resolveTenant(ctx context.Context, req loginRequest) (string, error) {
	if raw := strings.TrimSpace(req.TenantID); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			return "", errTenantRequired
		}
		tenantID := parsed.String()
		if h.tenants == nil {
			// 测试或未注入组织解析器时退化为仅校验 UUID 格式。
			return tenantID, nil
		}
		found, err := h.tenants.GetByID(ctx, tenantID)
		if err != nil {
			return "", err
		}
		return found.ID, nil
	}
	if h.tenants == nil {
		return "", errTenantRequired
	}
	slug := strings.TrimSpace(req.TenantSlug)
	var (
		found *tenant.Tenant
		err   error
	)
	if slug != "" {
		found, err = h.tenants.GetBySlug(ctx, slug)
	} else {
		found, err = h.tenants.Default(ctx)
	}
	if err != nil {
		return "", err
	}
	return found.ID, nil
}

// issueToken 优先签发带安全纪元与用户名的令牌，兼容测试中的最小签发器。
func (h *LoginHandler) issueToken(u *user.User) (string, error) {
	if issuer, ok := h.issuer.(interface {
		IssueForWithEpoch(tenantID, userID, username string, securityEpoch int64, now time.Time) (string, error)
	}); ok {
		return issuer.IssueForWithEpoch(u.TenantID, u.ID, u.Username, u.SecurityEpoch, h.now())
	}
	if issuer, ok := h.issuer.(interface {
		IssueFor(tenantID, userID, username string, now time.Time) (string, error)
	}); ok {
		return issuer.IssueFor(u.TenantID, u.ID, u.Username, h.now())
	}
	return h.issuer.Issue(u.TenantID, u.ID, h.now())
}

func (h *LoginHandler) reject(w http.ResponseWriter, r *http.Request, tenantID string) {
	logx.WithContext(r.Context()).Info("登录失败: 凭据无效或用户不可用")
	h.record(r, tenantID, "", audit.ResultFailure, "invalid_credentials")
	writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
}

// record 同步写审计；失败只记运行日志，不影响登录响应。
func (h *LoginHandler) record(r *http.Request, tenantID, userID, result, reason string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Action:    audit.ActionLogin,
		Resource:  audit.ResourceSession,
		Result:    result,
		Reason:    reason,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入审计日志失败: %v", err)
	}
}

// clientIP 只取直连地址，不信任可伪造的转发头。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
