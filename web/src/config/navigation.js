/**
 * 导航单一数据源 —— 菜单、路由、守卫、面包屑、命令面板共用。
 *
 * V2.0：核心系统管理为用户/角色/权限/系统设置/定时任务（+ 审计留痕）；
 * 文件/业务任务/通知/模块目录归入扩展分组，仍可按权限显示，不进默认核心叙事。
 */

export const NAV_GROUPS = [
  { key: 'groupWorkspace', order: 10 },
  { key: 'groupSystem', order: 20 },
  { key: 'groupExtension', order: 30 }
]

export const NAV_ITEMS = [
  { path: '/dashboard', labelKey: 'dashboard', icon: 'DataAnalysis', group: 'groupWorkspace', component: 'Dashboard', order: 10 },
  {
    path: '/users', labelKey: 'users', icon: 'User', group: 'groupSystem', component: 'Users', order: 20,
    permission: { object: '/api/v1/users', action: 'GET' }
  },
  {
    path: '/access', labelKey: 'accessSecurity', icon: 'Lock', group: 'groupSystem', component: 'AccessSecurity', order: 21,
    permission: { object: '/api/v1/users', action: 'GET' }
  },
  {
    path: '/roles', labelKey: 'roles', icon: 'UserFilled', group: 'groupSystem', component: 'Roles', order: 30,
    permission: { object: '/api/v1/roles', action: 'GET' }
  },
  {
    path: '/permissions', labelKey: 'permissions', icon: 'Key', group: 'groupSystem', component: 'Permissions', order: 40,
    permission: { object: '/api/v1/authz/permissions', action: 'GET' }
  },
  {
    path: '/settings', labelKey: 'systemSettings', icon: 'Setting', group: 'groupSystem', component: 'Settings', order: 50,
    permission: { object: '/api/v1/system/settings', action: 'GET' }
  },
  {
    path: '/scheduler', labelKey: 'scheduledTasks', icon: 'Timer', group: 'groupSystem', component: 'Scheduler', order: 60,
    permission: { object: '/api/v1/scheduler/jobs', action: 'GET' }
  },
  {
    path: '/resource-schedule', labelKey: 'resourceSchedule', icon: 'Odometer', group: 'groupSystem', component: 'ResourceSchedule', order: 65,
    permission: { object: '/api/v1/system/resource-schedule', action: 'GET' }
  },
  {
    path: '/telegram', labelKey: 'telegramNotify', icon: 'Promotion', group: 'groupSystem', component: 'TelegramNotify', order: 66,
    permission: { object: '/api/v1/telegram/settings', action: 'GET' }
  },
  {
    path: '/audit', labelKey: 'auditLogs', icon: 'Document', group: 'groupSystem', component: 'Audit', order: 70,
    permission: { object: '/api/v1/audit-logs', action: 'GET' }
  },
  {
    path: '/files', labelKey: 'files', icon: 'FolderOpened', group: 'groupExtension', component: 'Files', order: 80,
    extension: true,
    permission: { object: '/api/v1/files', action: 'GET' }
  },
  {
    path: '/tasks', labelKey: 'tasks', icon: 'List', group: 'groupExtension', component: 'Tasks', order: 90,
    extension: true,
    permission: { object: '/api/v1/tasks', action: 'GET' }
  },
  {
    path: '/notifications', labelKey: 'notifications', icon: 'Bell', group: 'groupExtension', component: 'Notifications', order: 100,
    extension: true,
    permission: { object: '/api/v1/notifications', action: 'GET' }
  },
  {
    path: '/open-api', labelKey: 'openApi', icon: 'Link', group: 'groupExtension', component: 'OpenAPI', order: 110,
    extension: true,
    permission: { object: '/api/v1/open-api/endpoints', action: 'GET' }
  },
  {
    path: '/modules', labelKey: 'platformModules', icon: 'Grid', group: 'groupExtension', component: 'PlatformModules', order: 120,
    extension: true,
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

/** 仅核心系统菜单（工作台 + 系统管理），用于母版默认叙事与派生裁剪。 */
export function coreNavItems(items = NAV_ITEMS) {
  return items.filter((item) => !item.extension)
}

/** 当前用户可见的扩展菜单项。 */
export function visibleExtensionItems(can, items = NAV_ITEMS) {
  return items.filter((item) => item.extension && isNavVisible(item, can))
}
