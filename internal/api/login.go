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
	"aggrelay/internal/metrics"
	"aggrelay/internal/ratelimit"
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

// LoginStore 抽象登录所需的用户查询与失败锁定状态写入。
type LoginStore interface {
	FindByUsername(ctx context.Context, tenantID, username string) (*user.User, error)
	RecordLoginFailure(ctx context.Context, tenantID, userID string, maxAttempts int, lockDuration time.Duration) error
	RecordLoginSuccess(ctx context.Context, tenantID, userID string) error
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
	store           LoginStore
	tenants         TenantResolver
	issuer          TokenIssuer
	audit           audit.Recorder
	security        audit.SecurityRecorder
	identityLimiter ratelimit.Allowance
	ttl             time.Duration
	dummyHash       string
	now             func() time.Time
	mfa             MFAStateReader
	tickets         ChallengeTicketIssuer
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

// WithIdentityLimiter 注入按租户+用户名的身份限流；未注入时跳过（单测兼容）。
func (h *LoginHandler) WithIdentityLimiter(limiter ratelimit.Allowance, security audit.SecurityRecorder) *LoginHandler {
	h.identityLimiter, h.security = limiter, security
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

	// 身份限流在查库/验密之前：存在与不存在的用户名同一桶，避免跨 IP 撞码与枚举差异。
	if h.rejectIfIdentityLimited(w, r, tenantID, username) {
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
	if user.IsLocked(u) {
		h.rejectAccount(w, r, tenantID, u.ID, "account_locked")
		return
	}

	matched, err := auth.VerifyPassword(u.PasswordHash, req.Password)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录校验密码失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if !matched {
		if err := h.store.RecordLoginFailure(r.Context(), u.TenantID, u.ID,
			user.MaxLoginFailures, user.LockDuration); err != nil {
			logx.WithContext(r.Context()).Errorf("记录登录失败次数失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		h.reject(w, r, tenantID)
		return
	}
	if !u.Active() {
		h.rejectAccountStatus(w, r, u)
		return
	}

	// 密码校验与令牌签发之间用户状态可能被管理员修改。签发前重新读取主库事实，
	// 并使用最新用户标识与 MFA 状态决定后续路径，避免 TOCTOU 绕过停用或二步验证。
	fresh, err := h.store.FindByUsername(r.Context(), tenantID, username)
	if errors.Is(err, user.ErrNotFound) || (err == nil && fresh == nil) {
		h.reject(w, r, tenantID)
		return
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("签发前复核用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if user.IsLocked(fresh) {
		h.rejectAccount(w, r, tenantID, fresh.ID, "account_locked")
		return
	}
	if !fresh.Active() {
		h.rejectAccountStatus(w, r, fresh)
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
			if err := h.store.RecordLoginSuccess(r.Context(), u.TenantID, u.ID); err != nil {
				logx.WithContext(r.Context()).Errorf("清除登录失败状态失败: %v", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
				return
			}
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

	if err := h.store.RecordLoginSuccess(r.Context(), u.TenantID, u.ID); err != nil {
		logx.WithContext(r.Context()).Errorf("记录登录成功失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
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

// rejectIfIdentityLimited 按租户+用户名消耗令牌；超限返回与 IP 限流一致的 429。
// 返回 true 表示已写入响应，调用方应立即返回。
func (h *LoginHandler) rejectIfIdentityLimited(w http.ResponseWriter, r *http.Request,
	tenantID, username string) bool {
	return rejectIfIdentityLimited(w, r, h.identityLimiter, h.security, tenantID, username)
}

// rejectIfIdentityLimited 是登录与 MFA 共用的身份限流判定。
func rejectIfIdentityLimited(w http.ResponseWriter, r *http.Request, limiter ratelimit.Allowance,
	security audit.SecurityRecorder, tenantID, username string) bool {
	if limiter == nil {
		return false
	}
	allowed, err := limiter.AllowContext(r.Context(), ratelimit.IdentityKey(tenantID, username))
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录身份限流判定失败: %v", err)
		metrics.RateLimitUnavailable()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"rate_limiter_unavailable","message":"限流服务暂不可用"}` + "\n"))
		return true
	}
	if allowed {
		return false
	}
	metrics.RateLimitRejected()
	recordIdentityRateLimited(r, security, tenantID, username)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "1")
	writeError(w, http.StatusTooManyRequests, "too_many_requests", "请求过于频繁，请稍后重试")
	return true
}

func recordIdentityRateLimited(r *http.Request, security audit.SecurityRecorder, tenantID, username string) {
	if security == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	truncated := username
	if len(truncated) > 32 {
		truncated = truncated[:32]
	}
	event := audit.SecurityEvent{
		EventType: audit.EventRateLimit,
		TenantID:  tenantID,
		Method:    r.Method,
		Route:     r.URL.Path,
		Reason:    "login_identity_rate_limited:" + truncated,
		ClientIP:  httpx.RemoteIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := security.RecordSecurity(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入身份限流安全事件失败: %v", err)
	}
}

func (h *LoginHandler) reject(w http.ResponseWriter, r *http.Request, tenantID string) {
	h.rejectWithReason(w, r, tenantID, "", "invalid_credentials")
}

func (h *LoginHandler) rejectWithReason(w http.ResponseWriter, r *http.Request,
	tenantID, userID, reason string) {
	logx.WithContext(r.Context()).Info("登录失败: 凭据无效或用户不可用")
	h.record(r, tenantID, userID, audit.ResultFailure, reason)
	writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
}

func (h *LoginHandler) rejectAccountStatus(w http.ResponseWriter, r *http.Request, u *user.User) {
	switch u.Status {
	case "frozen":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_frozen")
	case "disabled":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_disabled")
	case "closing":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_closing")
	case "closed":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_closed")
	case "pending":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_pending")
	case "locked":
		h.rejectAccount(w, r, u.TenantID, u.ID, "account_locked")
	default:
		// 未知状态按不可用处理，但不向外暴露内部状态值。
		h.reject(w, r, u.TenantID)
	}
}

func (h *LoginHandler) rejectAccount(w http.ResponseWriter, r *http.Request,
	tenantID, userID, code string) {
	messages := map[string]string{
		"account_frozen":   "账户已被冻结，暂时无法登录，请联系平台客服。",
		"account_disabled": "账户已被管理员禁用，如有疑问请联系客服。",
		"account_closing":  "账户正在注销处理中，暂时无法登录。",
		"account_closed":   "该账户已注销，无法继续登录。",
		"account_pending":  "账户尚未激活，请完成激活后登录。",
		"account_locked":   "登录失败次数过多，账户已暂时锁定，请稍后重试或联系客服。",
	}
	message, ok := messages[code]
	if !ok {
		h.reject(w, r, tenantID)
		return
	}
	logx.WithContext(r.Context()).Info("登录失败: 账户状态不允许登录")
	h.record(r, tenantID, userID, audit.ResultFailure, code)
	writeError(w, http.StatusForbidden, code, message)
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
