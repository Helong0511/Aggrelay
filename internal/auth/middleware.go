package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/httpx"
	"aggrelay/internal/metrics"
)

// TokenVerifier 抽象令牌校验，便于测试替换。
type TokenVerifier interface {
	Verify(raw string, now time.Time) (*Claims, error)
}

// SessionChecker 用数据库事实校验用户、租户状态与安全纪元。
type SessionChecker interface {
	Check(ctx context.Context, tenantID, userID string, securityEpoch int64) error
}

// SessionToucher 刷新活跃会话的最近访问时间，用于在线状态判定。
type SessionToucher interface {
	TouchSession(ctx context.Context, tenantID, userID, sessionID string) error
}

type claimsKey struct{}

// RequireAuth 校验 Authorization Bearer 令牌，失败统一返回 401。
func RequireAuth(verifier TokenVerifier) func(next http.HandlerFunc) http.HandlerFunc {
	return RequireAuthWithEvents(verifier, nil)
}

// RequireAuthWithEvents 在认证失败时写安全事件。recorder 为空时不写事件。
// 事件只记录固定原因码，不记录令牌原文或校验器错误细节。
func RequireAuthWithEvents(verifier TokenVerifier, recorder audit.SecurityRecorder) func(next http.HandlerFunc) http.HandlerFunc {
	return RequireAuthWithSessionEvents(verifier, nil, recorder)
}

// RequireAuthWithSessionEvents 在 JWT 校验后继续核对数据库会话事实。
// security_epoch 从 1 起，旧令牌缺少 sev 时解析为 0，会在此处立即失效。
func RequireAuthWithSessionEvents(verifier TokenVerifier, checker SessionChecker, recorder audit.SecurityRecorder) func(next http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok {
				logx.WithContext(r.Context()).Info("认证失败: 缺少 Bearer 令牌")
				metrics.AuthFailure("missing_bearer")
				recordAuthFailure(r, recorder, "missing_bearer")
				writeUnauthorized(w)
				return
			}
			claims, err := verifier.Verify(raw, time.Now())
			if err != nil {
				// 只记录失败原因，不记录令牌原文。
				logx.WithContext(r.Context()).Infof("认证失败: %v", err)
				metrics.AuthFailure("invalid_token")
				recordAuthFailure(r, recorder, "invalid_token")
				writeUnauthorized(w)
				return
			}
			if checker != nil {
				if err := checker.Check(r.Context(), claims.TenantID, claims.UserID, claims.SecurityEpoch); err != nil {
					logx.WithContext(r.Context()).Infof("认证失败: 会话状态已失效: %v", err)
					metrics.AuthFailure("invalid_session")
					recordAuthFailure(r, recorder, "invalid_session")
					writeUnauthorized(w)
					return
				}
				if claims.SessionID != "" {
					if toucher, ok := checker.(SessionToucher); ok {
						if err := toucher.TouchSession(r.Context(), claims.TenantID, claims.UserID, claims.SessionID); err != nil {
							logx.WithContext(r.Context()).Infof("刷新会话活跃时间失败: %v", err)
						}
					}
				}
			}
			next(w, r.WithContext(context.WithValue(r.Context(), claimsKey{}, claims)))
		}
	}
}

// recordAuthFailure 同步写认证失败安全事件；失败只记运行日志，不改变 401 响应。
func recordAuthFailure(r *http.Request, recorder audit.SecurityRecorder, reason string) {
	if recorder == nil {
		return
	}
	ctx, cancel := httpx.DetachedAuditContext(r)
	defer cancel()
	event := audit.SecurityEvent{
		EventType: audit.EventAuthFailure,
		Method:    r.Method,
		Route:     r.URL.Path,
		Reason:    reason,
		ClientIP:  httpx.RemoteIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := recorder.RecordSecurity(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入认证失败安全事件失败: %v", err)
	}
}

// ClaimsFromContext 返回认证后的令牌声明。
func ClaimsFromContext(ctx context.Context) (*Claims, bool) {
	claims, ok := ctx.Value(claimsKey{}).(*Claims)
	return claims, ok
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("WWW-Authenticate", "Bearer")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":    "unauthorized",
		"message": "未认证",
	})
}
