// Package authz 提供基于 Casbin 的多租户 RBAC 授权。
package authz

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"
	"github.com/casbin/casbin/v3/persist"
	"github.com/zeromicro/go-zero/core/logx"
)

//go:embed model.conf
var modelText string

// DefaultSyncInterval 是多实例策略版本轮询的默认间隔。
const DefaultSyncInterval = 2 * time.Second

var (
	// ErrEmptyTenant 表示租户标识为空。
	ErrEmptyTenant = errors.New("租户标识不能为空")
	// ErrEmptyUser 表示用户标识为空。
	ErrEmptyUser = errors.New("用户标识不能为空")
	// ErrEmptyRole 表示角色标识为空。
	ErrEmptyRole = errors.New("角色标识不能为空")
	// ErrEmptyPermission 表示权限对象或动作为空。
	ErrEmptyPermission = errors.New("权限对象与动作不能为空")
	// ErrUnknownPermissionCode 表示语义权限码无法解析。
	ErrUnknownPermissionCode = errors.New("未知语义权限码")
)

// PermissionCodeResolver 将语义码解析为 Casbin 使用的 path+method。
type PermissionCodeResolver interface {
	ResolvePermissionCode(ctx context.Context, code string) (object, action string, err error)
}

// Enforcer 以租户 domain 隔离角色和策略，未匹配任何策略时默认拒绝。
type Enforcer struct {
	mu           sync.RWMutex
	e            *casbin.Enforcer
	adapter      persist.Adapter
	version      *PolicyVersion
	localVersion int64
	codeResolver PermissionCodeResolver
}

// New 使用内置模型构造纯内存授权器，初始没有任何策略，写操作不持久化。
func New() (*Enforcer, error) {
	return NewWithAdapter(nil)
}

// NewWithAdapter 使用内置模型与适配器构造授权器。适配器非空时，构造过程会
// 立即从存储加载既有策略，且后续写操作自动持久化；为空则退化为纯内存模式。
func NewWithAdapter(adapter persist.Adapter) (*Enforcer, error) {
	m, err := model.NewModelFromString(modelText)
	if err != nil {
		return nil, fmt.Errorf("加载授权模型失败: %w", err)
	}
	var e *casbin.Enforcer
	if adapter == nil {
		e, err = casbin.NewEnforcer(m)
	} else {
		e, err = casbin.NewEnforcer(m, adapter)
	}
	if err != nil {
		return nil, fmt.Errorf("初始化授权器失败: %w", err)
	}
	enforcer := &Enforcer{e: e, adapter: adapter}
	if provider, ok := adapter.(interface{ PolicyVersion() *PolicyVersion }); ok {
		enforcer.version = provider.PolicyVersion()
	}
	return enforcer, nil
}

// WithCodeResolver 启用语义码双轨：Authorize 在收到 code 形态对象时先解析为 path+method。
func (a *Enforcer) WithCodeResolver(r PermissionCodeResolver) *Enforcer {
	a.codeResolver = r
	return a
}

// GrantRole 在指定租户内为用户绑定角色，角色不能跨租户复用。
func (a *Enforcer) GrantRole(tenantID, userID, role string) error {
	if err := validateTenantUser(tenantID, userID); err != nil {
		return err
	}
	if strings.TrimSpace(role) == "" {
		return ErrEmptyRole
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.e.AddNamedGroupingPolicy("g", userID, role, tenantID); err != nil {
		return fmt.Errorf("绑定角色失败: %w", err)
	}
	return nil
}

// RevokeRole 解除指定租户内用户的角色绑定。
func (a *Enforcer) RevokeRole(tenantID, userID, role string) error {
	if err := validateTenantUser(tenantID, userID); err != nil {
		return err
	}
	if strings.TrimSpace(role) == "" {
		return ErrEmptyRole
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.e.RemoveNamedGroupingPolicy("g", userID, role, tenantID); err != nil {
		return fmt.Errorf("解除角色失败: %w", err)
	}
	return nil
}

// GrantPermission 在指定租户内为角色授予对象与动作，obj 支持 keyMatch2 路径参数。
func (a *Enforcer) GrantPermission(tenantID, role, obj, act string) error {
	if strings.TrimSpace(tenantID) == "" {
		return ErrEmptyTenant
	}
	if strings.TrimSpace(role) == "" {
		return ErrEmptyRole
	}
	if strings.TrimSpace(obj) == "" || strings.TrimSpace(act) == "" {
		return ErrEmptyPermission
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.e.AddNamedPolicy("p", role, tenantID, obj, act); err != nil {
		return fmt.Errorf("授予权限失败: %w", err)
	}
	return nil
}

// RevokePermission 撤销指定租户内角色对某个对象与动作的授权。
func (a *Enforcer) RevokePermission(tenantID, role, obj, act string) error {
	if strings.TrimSpace(tenantID) == "" {
		return ErrEmptyTenant
	}
	if strings.TrimSpace(role) == "" {
		return ErrEmptyRole
	}
	if strings.TrimSpace(obj) == "" || strings.TrimSpace(act) == "" {
		return ErrEmptyPermission
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.e.RemoveNamedPolicy("p", role, tenantID, obj, act); err != nil {
		return fmt.Errorf("撤销权限失败: %w", err)
	}
	return nil
}

// Authorize 判断用户在指定租户内是否可对 obj 执行 act。默认拒绝。
// 若 obj 为语义码形态（含冒号且不以 / 开头）且已配置 CodeResolver，则先解析为 path+method；
// 解析后的 action 覆盖入参 act（语义码自带动作）。
func (a *Enforcer) Authorize(ctx context.Context, tenantID, userID, obj, act string) (bool, error) {
	if err := validateTenantUser(tenantID, userID); err != nil {
		return false, err
	}
	obj = strings.TrimSpace(obj)
	act = strings.TrimSpace(act)
	if looksLikeSemanticCode(obj) && a.codeResolver != nil {
		resolvedObj, resolvedAct, err := a.codeResolver.ResolvePermissionCode(ctx, obj)
		if err != nil {
			return false, fmt.Errorf("%w: %v", ErrUnknownPermissionCode, err)
		}
		obj, act = resolvedObj, resolvedAct
	}
	if obj == "" || act == "" {
		return false, ErrEmptyPermission
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	allowed, err := a.e.Enforce(userID, tenantID, obj, act)
	if err != nil {
		return false, fmt.Errorf("授权判定失败: %w", err)
	}
	return allowed, nil
}

func looksLikeSemanticCode(obj string) bool {
	return obj != "" && !strings.HasPrefix(obj, "/") && strings.Contains(obj, ":")
}

// RoleBinding 是租户内的一条用户角色绑定。
type RoleBinding struct {
	UserID string
	Role   string
}

// Policy 是租户内的一条角色权限策略。
type Policy struct {
	Role   string
	Object string
	Action string
}

// ListRoles 返回租户内的全部角色绑定。
func (a *Enforcer) ListRoles(tenantID string) ([]RoleBinding, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, ErrEmptyTenant
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	raw, err := a.e.GetNamedGroupingPolicy("g")
	if err != nil {
		return nil, fmt.Errorf("读取角色绑定失败: %w", err)
	}
	out := make([]RoleBinding, 0, len(raw))
	for _, rule := range raw {
		// g 规则格式：用户, 角色, 租户
		if len(rule) < 3 || rule[2] != tenantID {
			continue
		}
		out = append(out, RoleBinding{UserID: rule[0], Role: rule[1]})
	}
	return out, nil
}

// ListPolicies 返回租户内的全部权限策略。
func (a *Enforcer) ListPolicies(tenantID string) ([]Policy, error) {
	if strings.TrimSpace(tenantID) == "" {
		return nil, ErrEmptyTenant
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	raw, err := a.e.GetNamedPolicy("p")
	if err != nil {
		return nil, fmt.Errorf("读取权限策略失败: %w", err)
	}
	out := make([]Policy, 0, len(raw))
	for _, rule := range raw {
		// p 规则格式：角色, 租户, 对象, 动作
		if len(rule) < 4 || rule[1] != tenantID {
			continue
		}
		out = append(out, Policy{Role: rule[0], Object: rule[2], Action: rule[3]})
	}
	return out, nil
}

// 系统内置角色。角色名固定，避免拼写错误产生无策略的空角色。
// admin = 超级管理员（最高权限，含任意用户安全凭据查看/重置）。
const (
	RoleAdmin      = "admin"
	RoleManager    = "manager"
	RoleFinance    = "finance"
	RoleOperations = "operations"
	RoleOperator   = "operator"
	RoleAgent      = "agent"
	RoleCustomer   = "customer"
	// 历史角色：0024 起软删除，仅用于读取旧绑定兼容。
	RoleMember = "member"
	RoleViewer = "viewer"
)

// IsKnownRole 判断角色是否为内置角色（含历史 member/viewer）。
// 自角色可配置化后，角色可由租户自定义；本函数只用于「内置角色」判定与缺省回退，
// 不能作为写入口的唯一白名单（写入口改用 RoleCatalog 查库）。
func IsKnownRole(role string) bool {
	switch role {
	case RoleAdmin, RoleManager, RoleFinance, RoleOperations,
		RoleOperator, RoleAgent, RoleCustomer, RoleMember, RoleViewer:
		return true
	default:
		return false
	}
}

// BuiltinRoles 返回当前生效的七个内置角色名，供迁移回填与门禁比对使用。
func BuiltinRoles() []string {
	return []string{
		RoleAdmin, RoleManager, RoleFinance, RoleOperations,
		RoleOperator, RoleAgent, RoleCustomer,
	}
}

// RolesForUser 直接返回用户在指定租户内的角色绑定，不依赖权限策略。
// 旧实现由 permissions 反推 roles：角色存在但尚未配置任何策略时 roles 会为空，
// 导致前端把有角色的用户误判为「无角色」。此处以 g 分组策略为唯一权威。
func (a *Enforcer) RolesForUser(tenantID, userID string) ([]string, error) {
	if err := validateTenantUser(tenantID, userID); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	raw, err := a.e.GetNamedGroupingPolicy("g")
	if err != nil {
		return nil, fmt.Errorf("读取角色绑定失败: %w", err)
	}
	seen := make(map[string]struct{})
	for _, rule := range raw {
		// g 规则格式：用户, 角色, 租户
		if len(rule) >= 3 && rule[0] == userID && rule[2] == tenantID {
			seen[rule[1]] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for role := range seen {
		out = append(out, role)
	}
	sort.Strings(out)
	return out, nil
}

// Reload 从适配器重新加载全部策略，使事务化直写 casbin_rule 的变更立即生效。
// 纯内存模式（无适配器）没有外部事实源，直接返回 nil。
// 若已接入策略版本表，同时刷新本地版本，避免写实例随后被 SyncLoop 重复全量加载。
func (a *Enforcer) Reload(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.adapter == nil {
		return nil
	}
	if err := a.e.LoadPolicy(); err != nil {
		return fmt.Errorf("重新加载授权策略失败: %w", err)
	}
	if a.version != nil {
		if current, err := a.version.Current(ctx); err == nil {
			a.localVersion = current
		}
	}
	return nil
}

// SyncFromDB 在数据库版本领先本地版本时重新加载策略。
func (a *Enforcer) SyncFromDB(ctx context.Context) error {
	if a.version == nil {
		return nil
	}
	current, err := a.version.Current(ctx)
	if err != nil {
		return err
	}
	a.mu.RLock()
	local := a.localVersion
	a.mu.RUnlock()
	if current <= local {
		return nil
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if current <= a.localVersion {
		return nil
	}
	if a.adapter == nil {
		a.localVersion = current
		return nil
	}
	if err := a.e.LoadPolicy(); err != nil {
		return fmt.Errorf("按版本重新加载授权策略失败: %w", err)
	}
	a.localVersion = current
	return nil
}

// StartSyncLoop 周期轮询策略版本，直到上下文取消。
func (a *Enforcer) StartSyncLoop(ctx context.Context, interval time.Duration) {
	if a == nil || a.version == nil {
		return
	}
	if interval <= 0 {
		interval = DefaultSyncInterval
	}
	sync := func() {
		if err := a.SyncFromDB(ctx); err != nil && ctx.Err() == nil {
			// 授权同步失败不终止服务；保留旧策略并在下一轮重试。
			logx.WithContext(ctx).Errorf("同步 Casbin 策略失败: %v", err)
		}
	}
	sync()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}

// PermissionsForUser 返回用户在指定租户内通过角色获得的全部权限。
func (a *Enforcer) PermissionsForUser(tenantID, userID string) ([]Policy, error) {
	if err := validateTenantUser(tenantID, userID); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	groups, err := a.e.GetNamedGroupingPolicy("g")
	if err != nil {
		return nil, fmt.Errorf("读取角色绑定失败: %w", err)
	}
	roles := make(map[string]struct{})
	for _, rule := range groups {
		// g 规则格式：用户, 角色, 租户
		if len(rule) >= 3 && rule[0] == userID && rule[2] == tenantID {
			roles[rule[1]] = struct{}{}
		}
	}
	raw, err := a.e.GetNamedPolicy("p")
	if err != nil {
		return nil, fmt.Errorf("读取权限策略失败: %w", err)
	}
	out := make([]Policy, 0)
	for _, rule := range raw {
		// p 规则格式：角色, 租户, 对象, 动作
		if len(rule) < 4 || rule[1] != tenantID {
			continue
		}
		if _, ok := roles[rule[0]]; !ok {
			continue
		}
		out = append(out, Policy{Role: rule[0], Object: rule[2], Action: rule[3]})
	}
	return out, nil
}

func validateTenantUser(tenantID, userID string) error {
	if strings.TrimSpace(tenantID) == "" {
		return ErrEmptyTenant
	}
	if strings.TrimSpace(userID) == "" {
		return ErrEmptyUser
	}
	return nil
}
