package api

import (
	"net/http"
	"sort"
	"time"

	"aggrelay/internal/auth"
	"aggrelay/internal/authz"
)

// PermissionLister 抽象当前用户权限查询，*authz.Enforcer 已实现。
type PermissionLister interface {
	PermissionsForUser(tenantID, userID string) ([]authz.Policy, error)
}

// Me 返回当前令牌的租户与用户标识，用于验证认证链路。
func Me(w http.ResponseWriter, r *http.Request) {
	me(w, r, nil)
}

// MeWithPermissions 在 Me 的基础上附带角色与权限，供前端按角色渲染菜单和操作。
func MeWithPermissions(lister PermissionLister) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		me(w, r, lister)
	}
}

func me(w http.ResponseWriter, r *http.Request, lister PermissionLister) {
	claims, ok := auth.ClaimsFromContext(r.Context())
	if !ok || claims == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "未认证")
		return
	}
	response := map[string]any{
		"tenant_id": claims.TenantID,
		"user_id":   claims.UserID,
	}
	if claims.Username != "" {
		response["username"] = claims.Username
	}
	if claims.ExpiresAt != nil {
		response["expires_at"] = claims.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if lister != nil {
		if policies, err := lister.PermissionsForUser(claims.TenantID, claims.UserID); err == nil {
			permissions := make([]map[string]string, 0, len(policies))
			roleSet := make(map[string]struct{})
			for _, p := range policies {
				permissions = append(permissions, map[string]string{
					"object": p.Object,
					"action": p.Action,
				})
				roleSet[p.Role] = struct{}{}
			}
			roles := make([]string, 0, len(roleSet))
			for role := range roleSet {
				roles = append(roles, role)
			}
			sort.Strings(roles)
			response["roles"] = roles
			response["permissions"] = permissions
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, response)
}
