package authz

import "strings"

const (
	// MaxRoleNameLength 限制角色名长度，避免策略表出现超长标识。
	MaxRoleNameLength = 64
	// MaxPermissionObjectLength 限制权限对象长度。
	MaxPermissionObjectLength = 256
	// MaxPermissionActionLength 限制权限动作长度。
	MaxPermissionActionLength = 32
)

// NormalizeRole 去除首尾空白并转小写，仅允许 ASCII 小写字母、数字与 . _ -。
// 与用户名规则保持一致，避免 Unicode 同形字符产生难以审计的重复角色。
func NormalizeRole(raw string) (string, bool) {
	role := strings.ToLower(strings.TrimSpace(raw))
	if len(role) == 0 || len(role) > MaxRoleNameLength {
		return "", false
	}
	for _, c := range role {
		allowed := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !allowed {
			return "", false
		}
	}
	return role, true
}

// NormalizePermission 去除对象与动作首尾空白并校验格式。对象必须以 / 开头，
// 支持 keyMatch2 的 :param 与 * 语法；动作不能为空，两者均只允许可见 ASCII。
func NormalizePermission(obj, act string) (string, string, bool) {
	obj = strings.TrimSpace(obj)
	act = strings.TrimSpace(act)
	if len(obj) == 0 || len(obj) > MaxPermissionObjectLength || obj[0] != '/' || !isVisibleASCII(obj) {
		return "", "", false
	}
	if len(act) == 0 || len(act) > MaxPermissionActionLength || !isVisibleASCII(act) {
		return "", "", false
	}
	return obj, act, true
}

// isVisibleASCII 判断字符串是否只由可打印 ASCII 组成，拒绝空白与控制字符。
func isVisibleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
