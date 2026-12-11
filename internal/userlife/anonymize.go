package userlife

import (
	"fmt"
	"strings"
)

// WithAnonymizeOnClose 开启确认注销时的联系信息匿名化（默认关闭）。
// 开启后会在同一事务内清空展示名/邮箱/电话/备注/扩展属性/外部编号，
// 并将显示名改为 closed_<用户短 id>；不改 username，已注销用户名不能再次注册。
// 密码哈希替换为不可登录占位，避免旧口令被撞库复用。
func WithAnonymizeOnClose(enabled bool) Option {
	return func(s *PostgresStore) { s.anonymizeOnClose = enabled }
}

// closedPasswordPlaceholder 是不可验证的占位哈希（非合法 Argon2 参数组合用途），
// 仅用于关闭登录能力；恢复已注销账户后须重置密码。
const closedPasswordPlaceholder = "$argon2id$v=19$m=65536,t=3,p=4$Y2xvc2Vk$Y2xvc2VkY2xvc2VkY2xvc2VkY2xvc2VkY2xvc2VkY2xvc2U"

func closedDisplayName(userID string) string {
	id := strings.ReplaceAll(userID, "-", "")
	if len(id) > 12 {
		id = id[:12]
	}
	return "closed_" + id
}

const anonymizeOnCloseQuery = `UPDATE users SET
display_name = $3,
email = '',
phone = '',
notes = '',
external_ref = '',
profile = '{}'::jsonb,
password_hash = $4,
updated_at = now()
WHERE tenant_id = $1::uuid AND id = $2::uuid AND status = 'closed'`

func (s *PostgresStore) shouldAnonymizeOnClose(operation string) bool {
	return s != nil && s.anonymizeOnClose && operation == OperationCloseConfirm
}

func anonymizeMetadataFlag() map[string]any {
	return map[string]any{"anonymized": true}
}

func validateClosedDisplayName(userID string) error {
	name := closedDisplayName(userID)
	if len(name) < 8 {
		return fmt.Errorf("%w: 注销匿名化显示名过短", ErrInvalidArgument)
	}
	return nil
}
