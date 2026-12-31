package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/tenant"
	"aggrelay/internal/user"
	"aggrelay/internal/userx"
)

// parseLoginInput 解析组织与凭据输入，并执行防枚举友好校验。
// 返回更新后的请求（附带登录尝试身份）、租户 ID 与规范化用户名；ok=false 时已写出响应。
func (h *LoginHandler) parseLoginInput(w http.ResponseWriter, r *http.Request, req loginRequest) (*http.Request, string, string, bool) {
	tenantID, err := h.resolveTenant(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, errTenantRequired):
			writeError(w, http.StatusBadRequest, "invalid_request", "tenant_id 必须为 UUID，或提供 tenant_slug")
			return r, "", "", false
		case errors.Is(err, tenant.ErrAmbiguous):
			writeError(w, http.StatusBadRequest, "invalid_request", "存在多个可用组织，请提供组织代码")
			return r, "", "", false
		case errors.Is(err, tenant.ErrNotFound):
			h.rejectCredential(w, r, "", "登录组织不存在或不可用")
			return r, "", "", false
		default:
			logx.WithContext(r.Context()).Errorf("解析登录组织失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return r, "", "", false
		}
	}
	username, ok := user.NormalizeUsername(req.Username)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request",
			"用户名必须为 3..128 字节，且仅含小写字母、数字、点、下划线或连字符")
		return r, "", "", false
	}
	r = withLoginAttempt(r, username)
	if req.Password == "" || len(req.Password) > maxPasswordLength {
		writeError(w, http.StatusBadRequest, "invalid_request", "密码不能为空且不超过 1024 字节")
		return r, "", "", false
	}
	return r, tenantID, username, true
}

// authenticate 完成用户查询、恒定时间防枚举哈希、密码校验、失败锁定与签发前 TOCTOU 复核。
// ok=false 时已写出对应的拒绝/错误响应。
func (h *LoginHandler) authenticate(w http.ResponseWriter, r *http.Request, tenantID, username, password string) (*user.User, bool) {
	u, err := h.store.FindByUsername(r.Context(), tenantID, username)
	if errors.Is(err, user.ErrNotFound) {
		// 用户不存在时仍执行一次哈希校验，降低通过响应时间枚举用户的可能。
		_, _ = auth.VerifyPassword(h.dummyHash, password)
		if h.rejectUnknownUserFailure(w, r, tenantID) {
			return nil, false
		}
		h.rejectUnknownUser(w, r, tenantID)
		return nil, false
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录查询用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return nil, false
	}
	if user.IsLocked(u) {
		h.rejectLocked(w, r, u)
		return nil, false
	}

	matched, err := auth.VerifyPassword(u.PasswordHash, password)
	if err != nil {
		logx.WithContext(r.Context()).Errorf("登录校验密码失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return nil, false
	}
	if !matched {
		if err := h.store.RecordLoginFailure(r.Context(), u.TenantID, u.ID,
			user.MaxLoginFailures, user.LockDuration); err != nil {
			logx.WithContext(r.Context()).Errorf("记录登录失败次数失败: %v", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
			return nil, false
		}
		if loginFailureLocks(u, h.now()) {
			until := h.now().UTC().Add(user.LockDuration)
			locked := *u
			locked.LockedUntil = &until
			h.recordLock(r, &locked)
			h.rejectLocked(w, r, &locked)
			return nil, false
		}
		h.rejectWrongPassword(w, r, tenantID)
		return nil, false
	}
	if !u.Active() {
		h.clearIPFailures(r, u.TenantID)
		h.rejectAccountStatus(w, r, u)
		return nil, false
	}

	// 密码校验与令牌签发之间用户状态可能被管理员修改。签发前重新读取主库事实，
	// 并使用最新用户标识与 MFA 状态决定后续路径，避免 TOCTOU 绕过停用或二步验证。
	fresh, err := h.store.FindByUsername(r.Context(), tenantID, username)
	if errors.Is(err, user.ErrNotFound) || (err == nil && fresh == nil) {
		h.reject(w, r, tenantID)
		return nil, false
	}
	if err != nil {
		logx.WithContext(r.Context()).Errorf("签发前复核用户失败: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "内部错误")
		return nil, false
	}
	if user.IsLocked(fresh) {
		h.rejectLocked(w, r, fresh)
		return nil, false
	}
	if !fresh.Active() {
		h.rejectAccountStatus(w, r, fresh)
		return nil, false
	}
	u = fresh
	return u, true
}

// issueOrChallenge 根据 MFA 状态签发挑战票据或访问令牌，并统一写入成功审计。
func (h *LoginHandler) issueOrChallenge(w http.ResponseWriter, r *http.Request, u *user.User) {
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
			h.clearIPFailures(r, u.TenantID)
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
	h.clearIPFailures(r, u.TenantID)
	token, err := h.issueToken(u, r)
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
