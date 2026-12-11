// Package api 的 mfa_challenge.go 完成登录的第二步：用挑战票据 + 谷歌验证码换取访问令牌。
//
// 安全边界：
//   - 密码校验通过后，若用户开启了谷歌验证码，登录接口只返回 202 与短期挑战票据，
//     绝不提前签发访问令牌；
//   - 挑战票据经 HMAC-SHA256 签名、5 分钟有效，并在数据库事务内以 jti 一次性消费；
//   - 验证码错误统一返回同一消息，避免通过错误差异枚举账号或状态。
package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/httpx"
	"aggrelay/internal/ratelimit"
	"aggrelay/internal/user"
	"aggrelay/internal/userx"
)

// ChallengeVerifier 抽象登录二步校验，*userx.Store 已实现。
type ChallengeVerifier interface {
	VerifyLoginMFA(ctx context.Context, tenantID, userID, jti, code, recoveryCode string, now time.Time) error
}

// ChallengeUserFinder 在验证码成功后重新读取用户状态，防止验证与签发之间被停用。
type ChallengeUserFinder interface {
	FindByID(ctx context.Context, tenantID, userID string) (*user.User, error)
}

// MFAChallengeHandler 用挑战票据换取访问令牌。
type MFAChallengeHandler struct {
	store           ChallengeVerifier
	users           ChallengeUserFinder
	tickets         *userx.TicketManager
	issuer          TokenIssuer
	ttl             time.Duration
	audit           audit.Recorder
	security        audit.SecurityRecorder
	identityLimiter ratelimit.Allowance
	now             func() time.Time
}

// WithIdentityLimiter 注入与登录共用的身份限流，防止绕过密码步后狂打验证码。
func (h *MFAChallengeHandler) WithIdentityLimiter(limiter ratelimit.Allowance, security audit.SecurityRecorder) *MFAChallengeHandler {
	h.identityLimiter, h.security = limiter, security
	return h
}

// WithUsers 注入用户事实源；生产装配必须提供，兼容旧测试时允许为空。
func (h *MFAChallengeHandler) WithUsers(users ChallengeUserFinder) *MFAChallengeHandler {
	h.users = users
	return h
}

// NewMFAChallengeHandler 构造登录二步处理器。
func NewMFAChallengeHandler(store ChallengeVerifier, tickets *userx.TicketManager,
	issuer TokenIssuer, ttl time.Duration, recorder audit.Recorder) (*MFAChallengeHandler, error) {
	if store == nil || tickets == nil || issuer == nil || ttl <= 0 {
		return nil, errors.New("登录二步处理器依赖不能为空")
	}
	return &MFAChallengeHandler{
		store: store, tickets: tickets, issuer: issuer, ttl: ttl,
		audit: recorder, now: time.Now,
	}, nil
}

type mfaChallengeRequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
	RecoveryCode   string `json:"recovery_code"`
}

// ServeHTTP POST /api/v1/auth/mfa/challenge
func (h *MFAChallengeHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxLoginBodyBytes)
	var req mfaChallengeRequest
	if err := httpx.DecodeBody(w, r, maxLoginBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是合法 JSON")
		return
	}
	req.Code, req.RecoveryCode = strings.TrimSpace(req.Code), strings.TrimSpace(req.RecoveryCode)
	if req.ChallengeToken == "" || (req.Code == "" && req.RecoveryCode == "") {
		writeError(w, http.StatusBadRequest, "invalid_request", "请提供挑战票据与验证码或恢复码")
		return
	}
	ticket, err := h.tickets.Parse(strings.TrimSpace(req.ChallengeToken))
	if err != nil {
		h.recordDetail(r, "", "", "", audit.ResultFailure, "invalid_challenge_ticket", "二次验证票据无效或已过期")
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "挑战票据无效或已过期")
		return
	}
	// 与登录同桶：优先用户名，缺省时回退 userID，避免 MFA 步绕过身份限流。
	identityName := strings.TrimSpace(ticket.Username)
	if identityName == "" {
		identityName = ticket.UserID
	}
	if rejectIfIdentityLimited(w, r, h.identityLimiter, h.security, ticket.TenantID, identityName) {
		return
	}
	if err := h.store.VerifyLoginMFA(r.Context(), ticket.TenantID, ticket.UserID,
		ticket.JTI, req.Code, req.RecoveryCode, h.now()); err != nil {
		h.recordDetail(r, ticket.TenantID, ticket.UserID, ticket.Username, audit.ResultFailure, "invalid_mfa_code", mfaFailureDetail(ticket.Username, "验证码或恢复码错误"))
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "验证码无效或挑战票据已被使用")
		return
	}
	var securityEpoch int64
	if h.users != nil {
		current, err := h.users.FindByID(r.Context(), ticket.TenantID, ticket.UserID)
		if err != nil && !errors.Is(err, user.ErrNotFound) {
			logx.WithContext(r.Context()).Errorf("登录二步签发前复核用户失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return
		}
		if errors.Is(err, user.ErrNotFound) || current == nil || !current.Active() {
			h.recordDetail(r, ticket.TenantID, ticket.UserID, ticket.Username, audit.ResultFailure, "user_unavailable", mfaFailureDetail(ticket.Username, "二次验证时账户不可用"))
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "验证码无效或挑战票据已被使用")
			return
		}
		securityEpoch = current.SecurityEpoch
	}
	token, err := h.issueToken(ticket, securityEpoch)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录二步签发令牌失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	h.recordDetail(r, ticket.TenantID, ticket.UserID, ticket.Username, audit.ResultSuccess, "mfa_verified", mfaFailureDetail(ticket.Username, "二次验证通过"))
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	writeJSON(w, http.StatusOK, loginResponse{
		Token:     token,
		TokenType: "Bearer",
		ExpiresIn: int64(h.ttl / time.Second),
		Username:  ticket.Username,
	})
}

func (h *MFAChallengeHandler) issueToken(ticket *userx.ChallengeTicket, securityEpoch int64) (string, error) {
	if issuer, ok := h.issuer.(interface {
		IssueForWithEpoch(tenantID, userID, username string, securityEpoch int64, now time.Time) (string, error)
	}); ok {
		return issuer.IssueForWithEpoch(ticket.TenantID, ticket.UserID, ticket.Username, securityEpoch, h.now())
	}
	if issuer, ok := h.issuer.(interface {
		IssueFor(tenantID, userID, username string, now time.Time) (string, error)
	}); ok {
		return issuer.IssueFor(ticket.TenantID, ticket.UserID, ticket.Username, h.now())
	}
	return h.issuer.Issue(ticket.TenantID, ticket.UserID, h.now())
}

func (h *MFAChallengeHandler) record(r *http.Request, tenantID, userID, result, reason string) {
	h.recordDetail(r, tenantID, userID, "", result, reason, "")
}

func mfaFailureDetail(username, text string) string {
	username = strings.TrimSpace(username)
	if username == "" {
		return text
	}
	return "用户 " + username + " " + text
}

func (h *MFAChallengeHandler) recordDetail(r *http.Request, tenantID, userID, username, result, reason, detail string) {
	if h.audit == nil {
		return
	}
	ctx, cancel := httpx.DetachedContext(r, 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  tenantID,
		UserID:    userID,
		Username:  strings.TrimSpace(username),
		Action:    audit.ActionLogin,
		Resource:  audit.ResourceSession,
		Result:    result,
		Reason:    reason,
		Detail:    detail,
		ClientIP:  clientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := h.audit.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入登录二步审计失败: %v", err)
	}
}
