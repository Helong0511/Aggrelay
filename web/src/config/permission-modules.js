/**
 * 面向操作人员的模块权限矩阵。
 *
 * 页面只展示功能模块的查看、新增、修改、删除、审批。
 * 保存时再展开为服务端仍在校验的路由权限，避免让操作人员直接处理接口和方法。
 */

export const MODULE_ACTIONS = [
  { id: 'view' },
  { id: 'create' },
  { id: 'update' },
  { id: 'delete' },
  { id: 'approve' }
]

export const PERMISSION_MODULES = [
  {
    id: 'users', name: 'users', section: 'system',
    actions: {
      view: [
        ['/api/v1/users', 'GET'],
        ['/api/v1/authz/roles', 'GET'],
        ['/api/v1/user-extensions', 'GET'],
        ['/api/v1/user-mfa', 'GET'],
        ['/api/v1/user-security', 'GET'],
        ['/api/v1/user-external-identities', 'GET'],
        ['/api/v1/users/login-locks', 'GET'],
        ['/api/v1/users/sessions', 'GET'],
        ['/api/v1/users/delete-preview', 'GET'],
        ['/api/v1/user-lifecycle', 'GET']
      ],
      create: [['/api/v1/users', 'POST']],
      update: [
        ['/api/v1/users', 'PUT'],
        ['/api/v1/users', 'POST'],
        ['/api/v1/users/login-unlock', 'POST'],
        ['/api/v1/users/force-logout', 'POST'],
        ['/api/v1/authz/roles', 'POST'],
        ['/api/v1/authz/roles', 'PUT'],
        ['/api/v1/authz/roles', 'DELETE'],
        ['/api/v1/user-extensions', 'PUT'],
        ['/api/v1/user-mfa', 'POST'],
        ['/api/v1/user-mfa', 'PUT'],
        ['/api/v1/user-security', 'PUT'],
        ['/api/v1/user-external-identities', 'POST'],
        ['/api/v1/user-external-identities', 'PUT'],
        ['/api/v1/user-lifecycle/freeze', 'POST'],
        ['/api/v1/user-lifecycle/unfreeze', 'POST'],
        ['/api/v1/user-lifecycle/disable', 'POST'],
        ['/api/v1/user-lifecycle/restore', 'POST'],
        ['/api/v1/user-lifecycle/lock', 'POST'],
        ['/api/v1/user-lifecycle/close', 'POST']
      ],
      delete: [
        ['/api/v1/user-mfa', 'DELETE'],
        ['/api/v1/user-security', 'DELETE'],
        ['/api/v1/user-external-identities', 'DELETE'],
        ['/api/v1/users/delete', 'DELETE']
      ],
      approve: [
        ['/api/v1/user-lifecycle/close-confirm', 'POST'],
        ['/api/v1/user-lifecycle/restore-closed', 'POST']
      ]
    }
  },
  {
    id: 'roles', name: 'roles', section: 'system',
    actions: {
      view: [['/api/v1/roles', 'GET']],
      create: [['/api/v1/roles', 'POST']],
      update: [['/api/v1/roles', 'PUT']],
      delete: [['/api/v1/roles', 'DELETE']]
    }
  },
  {
    id: 'permissions', name: 'permissions', section: 'system',
    actions: {
      view: [
        ['/api/v1/authz/permissions', 'GET'],
        ['/api/v1/permission-catalog', 'GET']
      ],
      update: [
        ['/api/v1/authz/permissions', 'PUT'],
        ['/api/v1/authz/permissions', 'POST'],
        ['/api/v1/authz/permissions', 'DELETE'],
        ['/api/v1/permission-catalog', 'PUT']
      ]
    }
  },
  {
    id: 'registrations', name: 'registrations', section: 'system',
    actions: {
      view: [['/api/v1/registrations', 'GET']],
      approve: [['/api/v1/registrations', 'POST']]
    }
  },
  {
    id: 'audit', name: 'audit', section: 'system',
    actions: {
      view: [['/api/v1/audit-logs', 'GET']]
    }
  },
  {
    id: 'settings', name: 'settings', section: 'system',
    actions: {
      view: [['/api/v1/system/settings', 'GET']],
      update: [['/api/v1/system/settings', 'PUT']]
    }
  },
  {
    id: 'scheduler', name: 'scheduler', section: 'system',
    actions: {
      view: [['/api/v1/scheduler/jobs', 'GET']],
      create: [['/api/v1/scheduler/jobs', 'POST']],
      update: [
        ['/api/v1/scheduler/jobs', 'PUT'],
        ['/api/v1/scheduler/jobs', 'POST']
      ],
      delete: [['/api/v1/scheduler/jobs', 'DELETE']]
    }
  },
  {
    id: 'resource', name: 'resource', section: 'system',
    actions: {
      view: [['/api/v1/system/resource-schedule', 'GET']]
    }
  },
  {
    id: 'files', name: 'files', section: 'business',
    actions: {
      view: [['/api/v1/files', 'GET']],
      create: [['/api/v1/files', 'POST']],
      update: [
        ['/api/v1/files', 'PUT'],
        ['/api/v1/files', 'POST']
      ],
      delete: [['/api/v1/files', 'DELETE']]
    }
  },
  {
    id: 'tasks', name: 'tasks', section: 'business',
    actions: {
      view: [['/api/v1/tasks', 'GET']],
      create: [['/api/v1/tasks', 'POST']],
      update: [['/api/v1/tasks', 'POST']],
      approve: [['/api/v1/tasks/approve', 'POST']]
    }
  },
  {
    id: 'notifications', name: 'notifications', section: 'business',
    actions: {
      view: [['/api/v1/notifications', 'GET']],
      update: [['/api/v1/notifications', 'POST']]
    }
  },
  {
    id: 'events', name: 'events', section: 'business',
    actions: {
      view: [['/api/v1/events', 'GET']],
      update: [['/api/v1/events', 'POST']]
    }
  },
  {
    id: 'openapi', name: 'openapi', section: 'business',
    actions: {
      view: [['/api/v1/open-api/endpoints', 'GET']],
      create: [['/api/v1/open-api/endpoints', 'POST']],
      update: [
        ['/api/v1/open-api/endpoints', 'PUT'],
        ['/api/v1/open-api/endpoints', 'POST']
      ],
      delete: [['/api/v1/open-api/endpoints', 'DELETE']]
    }
  },
  {
    id: 'telegram', name: 'telegram', section: 'system',
    actions: {
      view: [['/api/v1/telegram/settings', 'GET']],
      update: [['/api/v1/telegram/settings', 'PUT']],
      approve: [['/api/v1/telegram/test', 'POST']]
    }
  },
  {
    id: 'modules', name: 'modules', section: 'business',
    actions: {
      view: [['/api/v1/platform/modules', 'GET']]
    }
  }
]

export function grantKey(object, action) {
  return `${object}|${action}`
}

export function cellId(moduleKey, action) {
  return `${moduleKey}|${action}`
}

export function grantsOf(module, action) {
  return module?.actions?.[action] || []
}

export function managedGrantKeys(modules = PERMISSION_MODULES) {
  const keys = new Set()
  for (const module of modules) {
      for (const action of MODULE_ACTIONS) {
      for (const [object, act] of grantsOf(module, action.id)) keys.add(grantKey(object, act))
    }
  }
  return keys
}

export function policySet(policies) {
  return new Set((policies || []).map((item) => grantKey(item.object, item.action)))
}

/** 全部映射权限都在时视为已授予；只命中一部分时视为部分授权。 */
export function actionState(grants, pairs) {
  if (!pairs.length) return 'off'
  let hit = 0
  for (const [object, action] of pairs) {
    if (grants.has(grantKey(object, action))) hit += 1
  }
  if (hit === 0) return 'off'
  if (hit === pairs.length) return 'on'
  return 'partial'
}

export function selectionFromPolicies(policies, modules = PERMISSION_MODULES) {
  const grants = policySet(policies)
  const selection = new Map()
  for (const module of modules) {
    for (const action of MODULE_ACTIONS) {
      const pairs = grantsOf(module, action.id)
      if (!pairs.length) continue
      selection.set(cellId(module.id, action.id), actionState(grants, pairs))
    }
  }
  return selection
}

/**
 * 把模块勾选还原为路由权限。
 * 未改动的部分授权保留原有子集；矩阵未覆盖的授权原样保留。
 */
export function policiesFromModules(currentPolicies, draft, baseline, modules = PERMISSION_MODULES) {
  const current = policySet(currentPolicies)
  const managed = managedGrantKeys(modules)
  const next = new Set([...current].filter((key) => !managed.has(key)))

  for (const module of modules) {
    for (const action of MODULE_ACTIONS) {
      const pairs = grantsOf(module, action.id)
      if (!pairs.length) continue
      const id = cellId(module.id, action.id)
      const now = draft.get(id) || 'off'
      const before = baseline.get(id) || 'off'
      const keepPartial = now === 'partial' || (now === before && before === 'partial')
      if (keepPartial) {
        for (const [object, act] of pairs) {
          const key = grantKey(object, act)
          if (current.has(key)) next.add(key)
        }
        continue
      }
      if (now === 'on') {
        for (const [object, act] of pairs) next.add(grantKey(object, act))
      }
    }
  }

  return [...next].sort().map((key) => {
    const split = key.lastIndexOf('|')
    return { object: key.slice(0, split), action: key.slice(split + 1) }
  })
}

/** 模块矩阵必须覆盖权限清单中的每一个路由权限，避免保存时丢失授权。 */
export function uncoveredCatalogGrants(catalog, modules = PERMISSION_MODULES) {
  const managed = managedGrantKeys(modules)
  const missing = []
  for (const entry of catalog || []) {
    for (const action of entry.actions || []) {
      const key = grantKey(entry.object, action)
      if (!managed.has(key)) missing.push(key)
    }
  }
  return missing
}
