package authz

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"aggrelay/internal/audit"
	"aggrelay/internal/auth"
	"aggrelay/internal/httpx"
	"aggrelay/internal/metrics"
)

// Authorizer 抽象权限判定，便于测试替换。
type Authorizer interface {
	Authorize(ctx context.Context, tenantID, userID, obj, act string) (bool, error)
}

// RequirePermission 在已认证请求上校验租户内权限。缺少认证声明返回 401，
// 无权限返回 403 并写安全审计，判定异常返回 500。recorder 为空时不写审计。
func RequirePermission(a Authorizer, recorder audit.Recorder, obj, act string) func(next http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			claims, ok := auth.ClaimsFromContext(r.Context())
			if !ok || claims == nil {
				logx.WithContext(r.Context()).Info("授权失败: 上下文缺少认证声明")
				writeAuthzError(w, http.StatusUnauthorized, "unauthorized", "未认证", true)
				return
			}
			allowed, err := a.Authorize(r.Context(), claims.TenantID, claims.UserID, obj, act)
			if err != nil {
				logx.WithContext(r.Context()).Errorf("授权判定异常: %v", err)
				writeAuthzError(w, http.StatusInternalServerError, "internal_error", "内部错误", false)
				return
			}
			if !allowed {
				logx.WithContext(r.Context()).Infof("授权拒绝: tenant=%s user=%s obj=%s act=%s",
					claims.TenantID, claims.UserID, obj, act)
				metrics.AuthzDenied()
				recordDenied(r, recorder, claims, obj, act)
				writeAuthzError(w, http.StatusForbidden, "forbidden", "无权访问", false)
				return
			}
			next(w, r)
		}
	}
}

// recordDenied 同步写入授权拒绝审计；失败只记运行日志，不改变 403 响应。
func recordDenied(r *http.Request, recorder audit.Recorder, claims *auth.Claims, obj, act string) {
	if recorder == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	event := audit.Event{
		TenantID:  claims.TenantID,
		UserID:    claims.UserID,
		Action:    audit.ActionAuthzDeny,
		Resource:  audit.ResourceAuthz,
		Result:    audit.ResultFailure,
		Reason:    "obj:" + obj + " act:" + act,
		ClientIP:  requestClientIP(r),
		UserAgent: r.UserAgent(),
		RequestID: httpx.RequestIDFromContext(r.Context()),
	}
	if err := recorder.Record(ctx, event); err != nil {
		logx.WithContext(r.Context()).Errorf("写入授权拒绝审计失败: %v", err)
	}
}

// requestClientIP 只取直连地址，不信任可伪造的转发头。
func requestClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeAuthzError(w http.ResponseWriter, status int, code, message string, unauthorized bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if unauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":    code,
		"message": message,
	})
}
