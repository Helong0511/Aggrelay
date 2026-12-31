/**
 * 权限清单 —— 与 internal/app/app.go 中 permitted(object, action, handler) 的真实路由一一对应。
 *
 * 阶段 8 起，服务端提供 GET /api/v1/permission-catalog 返回可编辑的功能点元数据
 * （标签、说明、分组、敏感标记、排序、展示开关），前端以服务端清单为准渲染矩阵；
 * 本文件保留为「零依赖的构建期事实源」，用于门禁双向比对与接口不可用时的降级。
 *
 * 约束：
 *   - 只登记真实存在的「资源对象 + 动作」组合，杜绝幽灵策略；
 *   - 新增路由必须同步 app.go、0016 回填、0017 admin 基线与本表，G14/G15 门禁会校验；
 *   - enabled 只影响矩阵展示，不是授权开关，服务端 permitted() 始终强制；
 *   - /metrics 是 Prometheus 端点，不经过 permitted()，故不在此清单内；
 *   - 本文件零依赖、无中文字符串，CI 可直接 import 执行。
 */

export const PERMISSION_ACTIONS = ['GET', 'POST', 'PUT', 'DELETE']

/** group 使用 i18n 语义键，调用方经 t() 解析。 */
export const PERMISSION_CATALOG = [
  { object: '/api/v1/files', group: 'files', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  { object: '/api/v1/tasks', group: 'tasks', actions: ['GET', 'POST'] },
  { object: '/api/v1/tasks/approve', group: 'tasks', actions: ['POST'] },
  { object: '/api/v1/notifications', group: 'notifications', actions: ['GET', 'POST'] },
  {
    object: '/api/v1/users', group: 'users',
    actions: ['GET', 'POST', 'PUT'],
    settings: true
  },
  { object: '/api/v1/users/login-locks', group: 'users', actions: ['GET'], settings: true },
  { object: '/api/v1/users/login-unlock', group: 'users', actions: ['POST'], settings: true },
  { object: '/api/v1/registrations', group: 'registrationReview', actions: ['GET', 'POST'] },
  { object: '/api/v1/authz/roles', group: 'permissions', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  { object: '/api/v1/authz/permissions', group: 'permissions', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  { object: '/api/v1/events', group: 'events', actions: ['GET', 'POST'] },
  { object: '/api/v1/roles', group: 'permissions', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  { object: '/api/v1/permission-catalog', group: 'permissions', actions: ['GET', 'PUT'] },
  { object: '/api/v1/audit-logs', group: 'permissions', actions: ['GET'] },
  { object: '/api/v1/platform/modules', group: 'platform', actions: ['GET'] },
  // V2.0：系统设置 / 定时任务 / 开放 API
  { object: '/api/v1/system/resource-schedule', group: 'system', actions: ['GET'] },
  { object: '/api/v1/system/settings', group: 'system', actions: ['GET', 'PUT'] },
  { object: '/api/v1/scheduler/jobs', group: 'system', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  { object: '/api/v1/open-api/endpoints', group: 'platform', actions: ['GET', 'POST', 'PUT', 'DELETE'] },
  // 阶段 9：用户主体类型 / 谷歌验证码 / 其它平台授权登录信息。
  {
    object: '/api/v1/user-extensions', group: 'userExtensions',
    actions: ['GET', 'PUT'], settings: true
  },
  {
    object: '/api/v1/user-mfa', group: 'userMfa',
    actions: ['GET', 'POST', 'PUT', 'DELETE'], settings: true
  },
  {
    object: '/api/v1/user-external-identities', group: 'externalIdentity',
    actions: ['GET', 'POST', 'PUT', 'DELETE'], settings: true
  },
  {
    object: '/api/v1/user-security', group: 'userSecurity',
    actions: ['GET', 'PUT', 'DELETE'], settings: true
  },
  // 用户生命周期状态查询与受控迁移。
  { object: '/api/v1/user-lifecycle', group: 'userLifecycle', actions: ['GET'], settings: true },
  { object: '/api/v1/user-lifecycle/freeze', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/unfreeze', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/disable', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/restore', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/lock', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/close', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/close-confirm', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/user-lifecycle/restore-closed', group: 'userLifecycle', actions: ['POST'], settings: true },
  { object: '/api/v1/users/sessions', group: 'users', actions: ['GET'], settings: true },
  { object: '/api/v1/users/force-logout', group: 'users', actions: ['POST'], settings: true },
  { object: '/api/v1/users/delete-preview', group: 'users', actions: ['GET'], settings: true },
  { object: '/api/v1/users/delete', group: 'users', actions: ['DELETE'], settings: true },
  { object: '/api/v1/telegram/settings', group: 'system', actions: ['GET', 'PUT'] },
  { object: '/api/v1/telegram/test', group: 'system', actions: ['POST'] }
]

/**
 * 内置角色基线：与 internal/authz/authz.go BuiltinRoles 七角色一致。
 * admin=超级管理员；运行时的可选角色以 GET /api/v1/roles 为准。
 */
export const ROLES = ['admin', 'manager', 'finance', 'operations', 'operator', 'agent', 'customer']

/** 角色定义接口：自定义角色创建后立即可用，无需改前端代码。 */
export const ROLE_SOURCE = '/api/v1/roles'
/** 功能点元数据接口：标签、说明、排序与展示开关由管理员在界面上修改。 */
export const CATALOG_SOURCE = '/api/v1/permission-catalog'

export function permissionKey(role, object, action) {
  return `${role}|${object}|${action}`
}

/** 展开为 (role, object, action) 全量组合，供门禁与矩阵做集合运算。 */
export function flattenCatalog(roles = ROLES, catalog = PERMISSION_CATALOG) {
  const rows = []
  for (const role of roles) {
    for (const entry of catalog) {
      for (const action of entry.actions) rows.push({ role, object: entry.object, action, group: entry.group })
    }
  }
  return rows
}

/** 校验清单自身：对象必须以 / 开头、动作在白名单内、同一对象 + 动作不得重复。 */
export function validateCatalogShape(catalog = PERMISSION_CATALOG) {
  const seen = new Set()
  for (const entry of catalog) {
    if (!entry.object.startsWith('/') || !entry.group || !Array.isArray(entry.actions)) return false
    for (const action of entry.actions) {
      if (!PERMISSION_ACTIONS.includes(action)) return false
      const key = `${entry.object}|${action}`
      if (seen.has(key)) return false
      seen.add(key)
    }
  }
  return true
}

/** 把服务端功能点清单转换为矩阵行；接口不可用时回退本地事实源。 */
export function toMatrixCatalog(items, fallback = PERMISSION_CATALOG) {
  if (!Array.isArray(items) || !items.length) return fallback
  const grouped = new Map()
  for (const item of items) {
    if (!item || !item.object || !item.action) continue
    if (item.enabled === false) continue
    const key = item.object
    if (!grouped.has(key)) {
      grouped.set(key, {
        object: item.object,
        group: item.module || groupForObject(item.object),
        label: item.label || '',
        description: item.description || '',
        isSensitive: !!item.is_sensitive,
        sortOrder: item.sort_order ?? 100,
        actions: []
      })
    }
    const row = grouped.get(key)
    if (!row.actions.includes(item.action)) row.actions.push(item.action)
  }
  return [...grouped.values()].sort((a, b) => a.sortOrder - b.sortOrder || a.object.localeCompare(b.object))
}

/** 本地事实源中 object 对应的分组，用于服务端 module 缺省时降级。 */
export function groupForObject(object) {
  return PERMISSION_CATALOG.find((entry) => entry.object === object)?.group || 'permissions'
}
