/**
 * 导航单一数据源 —— 菜单、路由、守卫、面包屑、命令面板共用。
 *
 * 设计约束：
 *   - 只登记语义键（labelKey），由调用方经 t() 解析，保证语言切换即时生效；
 *   - 图标用全局注册组件的「字符串名」，本文件零依赖，CI 无需 node_modules 即可 import 执行；
 *   - 派生项目替换本表即可裁剪 / 新增模块，不必改 MainLayout、router 或守卫；
 *   - 每项 permission 与服务端 permitted(object, action) 完全同源，前端隐藏不是授权（ASVS V4.1.1）。
 */

export const NAV_GROUPS = [
  { key: 'groupWorkspace', order: 10 },
  { key: 'groupBusiness', order: 20 },
  { key: 'groupAccess', order: 30 },
  { key: 'groupPlatform', order: 40 }
]

export const NAV_ITEMS = [
  { path: '/dashboard', labelKey: 'dashboard', icon: 'DataAnalysis', group: 'groupWorkspace', component: 'Dashboard', order: 10 },
  { path: '/files', labelKey: 'files', icon: 'FolderOpened', group: 'groupBusiness', component: 'Files', order: 20 },
  { path: '/tasks', labelKey: 'tasks', icon: 'List', group: 'groupBusiness', component: 'Tasks', order: 30 },
  { path: '/notifications', labelKey: 'notifications', icon: 'Bell', group: 'groupBusiness', component: 'Notifications', order: 40 },
  {
    path: '/users', labelKey: 'users', icon: 'User', group: 'groupAccess', component: 'Users', order: 50,
    permission: { object: '/api/v1/users', action: 'GET' }
  },
  {
    path: '/roles', labelKey: 'roles', icon: 'UserFilled', group: 'groupAccess', component: 'Roles', order: 55,
    permission: { object: '/api/v1/roles', action: 'GET' }
  },
  {
    path: '/permissions', labelKey: 'permissions', icon: 'Key', group: 'groupAccess', component: 'Permissions', order: 60,
    permission: { object: '/api/v1/authz/permissions', action: 'GET' }
  },
  {
    path: '/audit', labelKey: 'auditLogs', icon: 'Document', group: 'groupAccess', component: 'Audit', order: 70,
    permission: { object: '/api/v1/audit-logs', action: 'GET' }
  },
  {
    path: '/modules', labelKey: 'platformModules', icon: 'Grid', group: 'groupPlatform', component: 'PlatformModules', order: 80,
    permission: { object: '/api/v1/platform/modules', action: 'GET' }
  }
]

/** 按分组返回可见菜单；空分组自动省略，避免出现无内容的分组标题。 */
export function navigationGroups(items = NAV_ITEMS) {
  return NAV_GROUPS
    .map((group) => ({
      ...group,
      items: items.filter((item) => item.group === group.key).sort((a, b) => a.order - b.order)
    }))
    .filter((group) => group.items.length > 0)
    .sort((a, b) => a.order - b.order)
}

export function findNavItem(path) {
  return NAV_ITEMS.find((item) => item.path === path) || null
}

/** 判断当前用户是否可见该导航项；权限尚未加载时返回 true，交后端兜底。 */
export function isNavVisible(item, can) {
  if (!item.permission) return true
  return can(item.permission.object, item.permission.action)
}
