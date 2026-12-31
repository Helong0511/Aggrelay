<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('权限策略') }}</h2>
        <p class="page-subtitle">{{ $t('按功能模块配置查看、新增、修改、删除与审批') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="loadAll" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
        <el-button
          v-if="activeTab === 'matrix'"
          v-permission="{ object: '/api/v1/authz/permissions', action: 'PUT' }"
          type="primary"
          :disabled="!hasChanges || saving"
          :loading="saving"
          @click="openSave"
        >
          <el-icon><Check /></el-icon>{{ $t('保存变更') }}<span v-if="hasChanges"> ({{ changeCount }})</span>
        </el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab" @tab-change="onTabChange">
      <el-tab-pane :label="$t('权限矩阵')" name="matrix">
        <div class="card" v-loading="loading">
          <div class="filter-row">
            <span class="filter-label">{{ $t('当前角色') }}</span>
            <el-select v-model="role" style="width: 180px" @change="onRoleChange">
              <el-option v-for="r in roleOptions" :key="r.name" :label="roleLabel(r)" :value="r.name">
                <span>{{ roleLabel(r) }}</span>
                <span class="small muted option-hint">{{ r.name }}</span>
              </el-option>
            </el-select>
            <el-input v-model="query" :placeholder="$t('搜索功能模块')" clearable style="width: 220px" :prefix-icon="Search" />
            <span class="small muted filter-count">{{ $t('已选 {p0} 项', { p0: grantedCount }) }}</span>
          </div>

          <p class="hint">{{ $t('选择角色后，勾选该角色可以使用的模块操作。') }}</p>
          <p class="hint">{{ $t('勾选新增、修改、删除或审批时，会同时打开查看。') }}</p>
          <p v-if="!canEdit" class="hint readonly">{{ $t('当前账号仅有查看权限，如需修改请联系管理员。') }}</p>

          <div v-if="loadError" class="state-block">
            <p>{{ $t('加载失败') }}：{{ loadError }}</p>
            <p v-if="loadRequestId" class="small">{{ $t('关联 ID') }}：{{ loadRequestId }}</p>
            <el-button size="small" @click="loadAll">{{ $t('重试') }}</el-button>
          </div>

          <template v-else>
            <el-table :data="visibleModules" size="small" stripe class="module-table">
              <el-table-column :label="$t('功能模块')" min-width="180">
                <template #default="{ row }">
                  <div class="module-cell">
                    <span>{{ moduleName(row.id) }}</span>
                    <span class="small muted">{{ groupName(row.section) }}</span>
                  </div>
                </template>
              </el-table-column>
              <el-table-column v-for="action in MODULE_ACTIONS" :key="action.id" :label="actionLabel(action.id)" width="88" align="center">
                <template #header>
                  <div class="col-head">
                    <span>{{ actionLabel(action.id) }}</span>
                    <el-checkbox
                      :model-value="columnChecked(action.id)"
                      :indeterminate="columnPartial(action.id)"
                      :disabled="!canEdit"
                      :aria-label="actionLabel(action.id)"
                      @change="(checked) => toggleColumn(action.id, checked)"
                    />
                  </div>
                </template>
                <template #default="{ row }">
                  <el-checkbox
                    v-if="hasAction(row, action.id)"
                    :model-value="cellState(row.id, action.id) === 'on'"
                    :indeterminate="cellState(row.id, action.id) === 'partial'"
                    :disabled="!canEdit"
                    :aria-label="`${moduleName(row.id)} ${actionLabel(action.id)}`"
                    @change="(checked) => toggle(row, action.id, checked)"
                  />
                  <span v-else class="muted">—</span>
                </template>
              </el-table-column>
              <el-table-column :label="$t('全部')" width="88" align="center">
                <template #default="{ row }">
                  <el-checkbox
                    :model-value="rowAllOn(row)"
                    :indeterminate="rowPartial(row)"
                    :disabled="!canEdit"
                    :aria-label="`${moduleName(row.id)} ${t('全部')}`"
                    @change="(checked) => toggleRow(row, checked)"
                  />
                </template>
              </el-table-column>
            </el-table>
            <div v-if="!visibleModules.length" class="state-block">
              <p>{{ $t('无匹配模块') }}</p>
              <el-button size="small" @click="clearFilters">{{ $t('清空筛选') }}</el-button>
            </div>
          </template>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-collapse class="advanced">
      <el-collapse-item :title="$t('高级设置')" name="catalog">
        <div class="card" v-loading="catalogLoading">
          <div class="filter-row">
            <el-input v-model="catalogQuery" :placeholder="$t('搜索功能点')" clearable style="width: 260px" :prefix-icon="Search" />
            <span class="small muted filter-count">{{ $t('共 {p0} 个功能点', { p0: catalogItems.length }) }}</span>
          </div>
          <p class="hint">{{ $t('标签、说明、分组、敏感标记、排序与展示开关均可修改；资源对象与动作固定，避免产生幽灵策略。') }}</p>
          <p class="hint">{{ $t('停用展示只隐藏矩阵中的行，不会撤销已有授权，也不会改变服务端鉴权。') }}</p>
          <p class="hint">{{ $t('服务端始终按真实路由强制鉴权，页面上的展示开关与勾选都不是授权边界。') }}</p>
          <p class="hint">{{ $t('勾选动作以授予权限，取消勾选以撤销；保存时在单个数据库事务内整体替换该角色权限。') }}</p>

          <el-table :data="visibleCatalog" stripe size="small" style="margin-top: 12px">
            <el-table-column prop="object" :label="$t('资源对象')" min-width="230" show-overflow-tooltip />
            <el-table-column prop="action" :label="$t('动作')" width="90" />
            <el-table-column prop="label" :label="$t('显示名称')" min-width="140" show-overflow-tooltip />
            <el-table-column prop="description" :label="$t('说明')" min-width="190" show-overflow-tooltip />
            <el-table-column :label="$t('分组')" width="130">
              <template #default="{ row }">{{ t(row.module) || row.module }}</template>
            </el-table-column>
            <el-table-column :label="$t('敏感')" width="80" align="center">
              <template #default="{ row }">
                <el-tag v-if="row.is_sensitive" size="small" type="warning" effect="plain">{{ $t('是') }}</el-tag>
                <span v-else class="muted">—</span>
              </template>
            </el-table-column>
            <el-table-column :label="$t('展示')" width="80" align="center">
              <template #default="{ row }">
                <el-switch :model-value="row.enabled" :disabled="!canEditCatalog" @change="(v) => quickToggle(row, v)" />
              </template>
            </el-table-column>
            <el-table-column :label="$t('使用中')" width="90" align="center">
              <template #default="{ row }">
                <el-tag v-if="row.in_use" size="small" type="success" effect="plain">{{ $t('是') }}</el-tag>
                <span v-else class="muted">—</span>
              </template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="100" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :disabled="!canEditCatalog" @click="openCatalogEdit(row)">
                  {{ $t('编辑') }}
                </el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-collapse-item>
    </el-collapse>

    <el-dialog v-model="saveVisible" :title="$t('保存权限')" width="520px" :close-on-click-modal="false">
      <p class="diff-summary">{{ $t('待新增 {p0} 项，待移除 {p1} 项', { p0: additions.length, p1: removals.length }) }}</p>
      <div v-if="moduleAdditions.length" class="diff-col">
        <div class="diff-title">{{ $t('新增授权') }}</div>
        <div v-for="item in moduleAdditions" :key="'add-' + item" class="diff-line">{{ item }}</div>
      </div>
      <div v-if="moduleRemovals.length" class="diff-col">
        <div class="diff-title danger">{{ $t('撤销授权') }}</div>
        <div v-for="item in moduleRemovals" :key="'del-' + item" class="diff-line">{{ item }}</div>
      </div>
      <p class="hint">{{ $t('本次变更在单个数据库事务内整体替换，要么全部生效，要么全部回滚。') }}</p>
      <template #footer>
        <el-button @click="saveVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="saveChanges">{{ $t('确定') }}</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="catalogDialog" :title="$t('编辑功能点')" width="500px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('资源对象 / 动作')">
          <el-input :model-value="`${catalogForm.object} · ${catalogForm.action}`" disabled />
        </el-form-item>
        <el-form-item :label="$t('显示名称')">
          <el-input v-model="catalogForm.label" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('说明')">
          <el-input v-model="catalogForm.description" type="textarea" :rows="2" maxlength="500" show-word-limit />
        </el-form-item>
        <div class="form-grid">
          <el-form-item :label="$t('分组')">
            <el-input v-model="catalogForm.module" maxlength="64" />
          </el-form-item>
          <el-form-item :label="$t('排序')">
            <el-input-number v-model="catalogForm.sort_order" :min="0" :max="100000" />
          </el-form-item>
        </div>
        <div class="form-grid">
          <el-form-item :label="$t('敏感操作')"><el-switch v-model="catalogForm.is_sensitive" /></el-form-item>
          <el-form-item :label="$t('在矩阵中展示')"><el-switch v-model="catalogForm.enabled" /></el-form-item>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="catalogDialog = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="catalogSaving" @click="saveCatalogPoint">{{ $t('保存') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Refresh, Check, Search } from '@element-plus/icons-vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { useAuthStore } from '../stores/auth'
import {
  PERMISSION_CATALOG, ROLES, ROLE_SOURCE, CATALOG_SOURCE,
  permissionKey, flattenCatalog, toMatrixCatalog
} from '../config/permission-catalog'
import {
  MODULE_ACTIONS, PERMISSION_MODULES, cellId, selectionFromPolicies, policiesFromModules
} from '../config/permission-modules'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const canEdit = computed(() => auth.can('/api/v1/authz/permissions', 'PUT'))
const canEditCatalog = computed(() => auth.can('/api/v1/permission-catalog', 'PUT'))

const activeTab = ref(route.query.tab === 'catalog' ? 'matrix' : 'matrix')
const loading = ref(false)
const catalogLoading = ref(false)
const saving = ref(false)
const catalogSaving = ref(false)
const role = ref(String(route.query.role || 'admin'))
const roleOptions = ref(ROLES.map((name) => ({ name, display_name: '' })))
const query = ref('')
const catalogQuery = ref('')
const catalogRows = ref(PERMISSION_CATALOG)
const catalogItems = ref([])
const granted = ref(new Set())
const draft = ref(new Map())
const baseline = ref(new Map())
const currentPolicies = ref([])
const loadError = ref('')
const loadRequestId = ref('')
const saveVisible = ref(false)
const saveError = ref('')
const catalogDialog = ref(false)
const catalogForm = reactive({
  id: 0, object: '', action: '', label: '', description: '',
  module: '', sort_order: 100, is_sensitive: false, enabled: true
})

function cellKey(object, action) { return permissionKey(role.value, object, action) }
function actionLabel(key) {
  return {
    view: t('查看'), create: t('新增'), update: t('修改'),
    delete: t('删除'), approve: t('审批')
  }[key] || key
}
function moduleName(key) {
  return {
    users: t('用户管理'), roles: t('角色管理'), permissions: t('权限配置'),
    registrations: t('注册审核'), audit: t('审计日志'), settings: t('系统设置'),
    scheduler: t('定时任务'), resource: t('资源调度'), files: t('文件中心'),
    tasks: t('任务中心'), notifications: t('通知中心'), events: t('事件中心'),
    openapi: t('开放接口'), modules: t('模块目录'), telegram: t('Telegram 通知')
  }[key] || key
}
function groupName(key) {
  return { system: t('系统管理'), business: t('业务功能') }[key] || key
}
function roleLabel(option) {
  const name = typeof option === 'string' ? option : option.name
  const label = typeof option === 'string' ? '' : option.display_name
  if (label) return label
  return {
    admin: t('超级管理员'), manager: t('管理员'), finance: t('财务'),
    operations: t('营运'), operator: t('操作员'), agent: t('代理'), customer: t('客户'),
    member: t('成员'), viewer: t('只读')
  }[name] || name
}
function syncUrl() {
  const next = { ...route.query }
  const set = (name, value) => { if (value) next[name] = value; else delete next[name] }
  set('role', role.value === 'admin' ? '' : role.value)
  set('tab', activeTab.value === 'matrix' ? '' : activeTab.value)
  router.replace({ query: next })
}
function onTabChange() { syncUrl() }
function onRoleChange() { syncUrl(); loadPolicies() }

const visibleModules = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return PERMISSION_MODULES
  return PERMISSION_MODULES.filter((row) =>
    moduleName(row.id).toLowerCase().includes(needle) || groupName(row.section).toLowerCase().includes(needle))
})
const roleRows = computed(() => flattenCatalog([role.value], catalogRows.value))
const grantedCount = computed(() => [...draft.value.values()].filter((state) => state === 'on' || state === 'partial').length)
const totalCount = computed(() => draft.value.size)
const additions = computed(() => {
  const next = new Set(policiesFromModules(currentPolicies.value, draft.value, baseline.value)
    .map((item) => cellKey(item.object, item.action)))
  return roleRows.value.filter((row) => next.has(cellKey(row.object, row.action)) && !granted.value.has(cellKey(row.object, row.action)))
})
const removals = computed(() => {
  const next = new Set(policiesFromModules(currentPolicies.value, draft.value, baseline.value)
    .map((item) => cellKey(item.object, item.action)))
  return [...granted.value]
    .filter((key) => !next.has(key))
    .map((key) => {
      const parts = key.split('|')
      return { object: parts[1], action: parts[2] }
    })
})
const hasChanges = computed(() => additions.value.length + removals.value.length > 0)
const changeCount = computed(() => additions.value.length + removals.value.length)
const moduleAdditions = computed(() => moduleDiff('on'))
const moduleRemovals = computed(() => moduleDiff('off'))
const visibleCatalog = computed(() => {
  const needle = catalogQuery.value.trim().toLowerCase()
  if (!needle) return catalogItems.value
  return catalogItems.value.filter((item) =>
    (item.object + ' ' + item.action + ' ' + item.label + ' ' + item.description).toLowerCase().includes(needle))
})

function moduleDiff(direction) {
  const lines = []
  for (const module of PERMISSION_MODULES) {
    for (const action of MODULE_ACTIONS) {
      if (!module.actions[action.id]) continue
      const id = cellId(module.id, action.id)
      const before = baseline.value.get(id) || 'off'
      const now = draft.value.get(id) || 'off'
      if (before === now) continue
      if (direction === 'on' && now === 'on') lines.push(`${moduleName(module.id)} · ${actionLabel(action.id)}`)
      if (direction === 'off' && now === 'off' && before !== 'off') lines.push(`${moduleName(module.id)} · ${actionLabel(action.id)}`)
    }
  }
  return lines
}

function hasAction(row, action) { return Array.isArray(row.actions[action]) && row.actions[action].length > 0 }
function cellState(moduleKey, action) { return draft.value.get(cellId(moduleKey, action)) || 'off' }
function rowActions(row) { return MODULE_ACTIONS.filter((action) => hasAction(row, action.id)) }
function rowAllOn(row) { return rowActions(row).every((action) => cellState(row.id, action.id) === 'on') }
function rowPartial(row) {
  const states = rowActions(row).map((action) => cellState(row.id, action.id))
  return states.some((state) => state !== 'off') && !rowAllOn(row)
}
function columnModules(action) { return PERMISSION_MODULES.filter((row) => hasAction(row, action)) }
function columnChecked(action) {
  const rows = columnModules(action)
  return rows.length > 0 && rows.every((row) => cellState(row.id, action) === 'on')
}
function columnPartial(action) {
  const rows = columnModules(action)
  return rows.some((row) => cellState(row.id, action) !== 'off') && !columnChecked(action)
}

async function loadRoles() {
  try {
    const res = await api.get(ROLE_SOURCE)
    const items = (res.items || []).filter((r) => r.enabled)
    if (items.length) {
      roleOptions.value = items
      if (!items.some((r) => r.name === role.value)) {
        role.value = items[0].name
        syncUrl()
      }
    }
  } catch { /* 保留内置角色降级，不阻断矩阵使用 */ }
}

async function loadCatalog() {
  catalogLoading.value = true
  try {
    const res = await api.get(CATALOG_SOURCE)
    catalogItems.value = res.items || []
    catalogRows.value = toMatrixCatalog(catalogItems.value)
  } catch {
    catalogItems.value = []
    catalogRows.value = PERMISSION_CATALOG
  } finally { catalogLoading.value = false }
}

async function loadPolicies() {
  loading.value = true
  loadError.value = ''
  loadRequestId.value = ''
  try {
    const res = await api.get('/api/v1/authz/permissions')
    const items = (res.items || []).filter((item) => item.role === role.value)
    currentPolicies.value = items.map((item) => ({ object: item.object, action: item.action }))
    const current = new Set(items.map((item) => cellKey(item.object, item.action)))
    granted.value = current
    const selection = selectionFromPolicies(currentPolicies.value)
    baseline.value = new Map(selection)
    draft.value = new Map(selection)
  } catch (err) {
    loadError.value = err?.classified?.message || err?.message || t('操作失败')
    loadRequestId.value = err?.requestId || ''
  } finally { loading.value = false }
}

function loadAll() { loadRoles(); loadCatalog(); loadPolicies() }

function toggle(row, action, checked) {
  const next = new Map(draft.value)
  next.set(cellId(row.id, action), checked ? 'on' : 'off')
  if (checked && action !== 'view' && hasAction(row, 'view')) next.set(cellId(row.id, 'view'), 'on')
  if (!checked && action === 'view') {
    for (const item of rowActions(row)) next.set(cellId(row.id, item.id), 'off')
  }
  draft.value = next
}
function toggleRow(row, checked) {
  const next = new Map(draft.value)
  for (const item of rowActions(row)) next.set(cellId(row.id, item.id), checked ? 'on' : 'off')
  draft.value = next
}
function toggleColumn(action, checked) {
  const next = new Map(draft.value)
  for (const row of columnModules(action)) {
    next.set(cellId(row.id, action), checked ? 'on' : 'off')
    if (checked && action !== 'view' && hasAction(row, 'view')) next.set(cellId(row.id, 'view'), 'on')
    if (!checked && action === 'view') {
      for (const item of rowActions(row)) next.set(cellId(row.id, item.id), 'off')
    }
  }
  draft.value = next
}
function clearFilters() { query.value = '' }
function openSave() {
  if (!canEdit.value || !hasChanges.value) return
  saveError.value = ''
  saveVisible.value = true
}

/** 事务化整组替换：不再逐条 POST/DELETE，杜绝部分成功造成的授权中间态。 */
async function saveChanges() {
  saving.value = true
  const policies = policiesFromModules(currentPolicies.value, draft.value, baseline.value)
  try {
    await api.put(`/api/v1/roles/${encodeURIComponent(role.value)}/permissions`, { policies })
    notify.success(t('权限变更已保存'))
    saveVisible.value = false
    await loadPolicies()
    await auth.refreshMe()
  } catch (err) {
    saveError.value = err?.classified?.message || err?.message || t('操作失败')
    notify.warning(t('权限变更失败，事务已整体回滚'))
  } finally { saving.value = false }
}

function openCatalogEdit(row) {
  Object.assign(catalogForm, {
    id: row.id, object: row.object, action: row.action,
    label: row.label || '', description: row.description || '',
    module: row.module || '', sort_order: row.sort_order ?? 100,
    is_sensitive: !!row.is_sensitive, enabled: row.enabled !== false
  })
  catalogDialog.value = true
}
function catalogPayload(form) {
  return {
    module: form.module, label: form.label, description: form.description,
    is_sensitive: form.is_sensitive, enabled: form.enabled, sort_order: form.sort_order
  }
}
async function saveCatalogPoint() {
  catalogSaving.value = true
  try {
    await api.put(`${CATALOG_SOURCE}/${catalogForm.id}`, catalogPayload(catalogForm))
    notify.success(t('功能点设置已保存'))
    catalogDialog.value = false
    await loadCatalog()
  } catch {
    // request.js 已统一提示，保留弹窗便于重试
  } finally { catalogSaving.value = false }
}
async function quickToggle(row, enabled) {
  if (!canEditCatalog.value) return
  try {
    await api.put(`${CATALOG_SOURCE}/${row.id}`, catalogPayload({ ...row, enabled }))
    await loadCatalog()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Permissions', 'toggle catalog item failed', { error: String(err) })
  }
}

onMounted(loadAll)
</script>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 4px; }
.head-actions { display: flex; gap: 8px; }
.card { padding: 16px; }
.filter-row { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; }
.filter-label { color: var(--fg-muted); font-size: 13px; }
.filter-count { margin-left: auto; }
.option-hint { float: right; margin-left: 12px; }
.hint { margin: 12px 0 4px; color: var(--fg-muted); font-size: 12px; line-height: 1.6; }
.hint.readonly { color: var(--warning); }
.module-table { margin-top: 12px; }
.module-cell { display: flex; flex-direction: column; gap: 2px; }
.col-head { display: flex; flex-direction: column; align-items: center; gap: 4px; line-height: 1.2; }
.advanced { margin-top: 16px; }
.state-block { padding: 40px 0; text-align: center; color: var(--fg-muted); }
.diff-summary { margin: 0 0 12px; }
.diff-col { margin-bottom: 12px; }
.diff-title { font-size: 12px; font-weight: 600; color: var(--success); }
.diff-title.danger { color: var(--danger); }
.diff-line { font-size: 12px; color: var(--fg-secondary); padding: 2px 0; word-break: break-all; }
.form-grid { display: flex; gap: 18px; flex-wrap: wrap; }
.form-grid > * { flex: 1; min-width: 160px; }
</style>
