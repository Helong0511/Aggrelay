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

// RoleReader 抽象角色绑定查询，供 /auth/me 与生命周期/登录锁处理器共用。
// 角色必须以 g 分组策略为权威：旧实现由权限策略反推角色，
// 角色存在但尚未配置任何权限时会误报「无角色」。
type RoleReader interface {
	RolesForUser(tenantID, userID string) ([]string, error)
}

// Me 返回当前令牌的租户与用户标识，用于验证认证链路。
func Me(w http.ResponseWriter, r *http.Request) {
	me(w, r, nil, 0)
}

// MeWithPermissions 在 Me 的基础上附带角色与权限，供前端按角色渲染菜单和操作。
// maxUploadBytes 为可选配置值，大于零时同时返回前端上传上限。
func MeWithPermissions(lister PermissionLister, maxUploadBytes ...int64) http.HandlerFunc {
	limit := int64(0)
	if len(maxUploadBytes) > 0 {
		limit = maxUploadBytes[0]
	}
	return func(w http.ResponseWriter, r *http.Request) {
		me(w, r, lister, limit)
	}
}

func me(w http.ResponseWriter, r *http.Request, lister PermissionLister, maxUploadBytes int64) {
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
	if maxUploadBytes > 0 {
		response["max_upload_bytes"] = maxUploadBytes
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
			// 优先以 g 分组策略为准；兼容只实现 PermissionLister 的测试替身。
			roles := make([]string, 0, len(roleSet))
			fromLister := false
			if rl, ok := lister.(RoleReader); ok {
				if bound, err := rl.RolesForUser(claims.TenantID, claims.UserID); err == nil {
					roles = append(roles, bound...)
					fromLister = true
				}
			}
			if !fromLister {
				for role := range roleSet {
					roles = append(roles, role)
				}
			}
			sort.Strings(roles)
			response["roles"] = roles
			response["permissions"] = permissions
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, response)
}
