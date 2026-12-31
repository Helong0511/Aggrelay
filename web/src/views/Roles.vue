<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('角色管理') }}</h2>
        <p class="page-subtitle">{{ $t('创建自定义角色 · 编辑角色设置 · 查看权限与用户数') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
        <el-button v-permission="{ object: '/api/v1/roles', action: 'POST' }" type="primary" @click="openCreate">
          <el-icon><Plus /></el-icon>{{ $t('新建角色') }}
        </el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div class="filter-row">
        <el-input v-model="query" :placeholder="$t('搜索角色名或显示名')" clearable style="width: 240px" :prefix-icon="Search" />
        <el-checkbox v-model="showDisabled" @change="() => {}">{{ $t('显示停用角色') }}</el-checkbox>
        <span class="small muted filter-count">{{ $t('共 {p0} 个角色', { p0: roles.length }) }}</span>
      </div>
      <p class="hint">{{ $t('内置角色不可删除或改名；自定义角色需先清空权限与用户绑定后才能删除。') }}</p>

      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <p v-if="requestId" class="small">{{ $t('关联 ID') }}：{{ requestId }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>

      <template v-else>
        <el-table :data="visibleRoles" stripe style="margin-top: 12px" row-key="name">
          <el-table-column prop="name" :label="$t('角色标识')" min-width="150">
            <template #default="{ row }">
              <code>{{ row.name }}</code>
              <el-tag v-if="row.is_system" size="small" type="info" effect="plain" class="tag-space">{{ $t('内置') }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="display_name" :label="$t('显示名')" min-width="130" />
          <el-table-column prop="description" :label="$t('说明')" min-width="220" show-overflow-tooltip />
          <el-table-column :label="$t('默认角色')" width="100" align="center">
            <template #default="{ row }">
              <el-tag v-if="row.is_default" size="small" type="success" effect="light">{{ $t('是') }}</el-tag>
              <span v-else class="muted">—</span>
            </template>
          </el-table-column>
          <el-table-column :label="$t('状态')" width="90" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.enabled ? 'success' : 'danger'" effect="light">
                {{ row.enabled ? $t('启用') : $t('停用') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="permission_count" :label="$t('权限数')" width="90" align="center" />
          <el-table-column prop="user_count" :label="$t('用户数')" width="90" align="center" />
          <el-table-column prop="sort_order" :label="$t('排序')" width="80" align="center" />
          <el-table-column :label="$t('更新时间')" width="170">
            <template #default="{ row }">{{ fmt(row.updated_at) }}</template>
          </el-table-column>
          <el-table-column :label="$t('操作')" width="220" fixed="right">
            <template #default="{ row }">
              <el-button link type="primary" size="small" @click="goPermissions(row)">{{ $t('配置权限') }}</el-button>
              <el-button
                v-permission="{ object: '/api/v1/roles', action: 'PUT' }"
                link type="primary" size="small" @click="openEdit(row)"
              >{{ $t('编辑') }}</el-button>
              <el-button
                v-permission="{ object: '/api/v1/roles', action: 'DELETE' }"
                link type="danger" size="small"
                :disabled="row.is_system || row.user_count > 0 || row.permission_count > 0"
                @click="remove(row)"
              >{{ $t('删除') }}</el-button>
            </template>
          </el-table-column>
        </el-table>

        <div v-if="!loading && !visibleRoles.length" class="state-block">
          <el-icon size="42" style="color: var(--border-strong)"><UserFilled /></el-icon>
          <p>{{ query ? $t('没有匹配的角色') : $t('暂无角色') }}</p>
        </div>
      </template>
    </div>

    <el-dialog v-model="dialogVisible" :title="editing ? $t('编辑角色') : $t('新建角色')" width="520px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('角色标识')">
          <el-input v-model="form.name" :disabled="editing" :placeholder="$t('小写字母、数字、点、下划线或连字符')" maxlength="64" />
          <span v-if="editing" class="small muted">{{ $t('角色标识创建后不可修改，避免历史授权失效。') }}</span>
        </el-form-item>
        <el-form-item :label="$t('显示名')">
          <el-input v-model="form.display_name" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('说明')">
          <el-input v-model="form.description" type="textarea" :rows="2" maxlength="500" show-word-limit />
        </el-form-item>
        <div class="form-grid">
          <el-form-item :label="$t('排序')">
            <el-input-number v-model="form.sort_order" :min="0" :max="100000" />
          </el-form-item>
          <el-form-item :label="$t('设为默认角色')">
            <el-switch v-model="form.is_default" />
          </el-form-item>
          <el-form-item :label="$t('启用')">
            <el-switch v-model="form.enabled" />
          </el-form-item>
        </div>
        <p class="hint">{{ $t('默认角色用于注册审批未指定角色时自动分配，同一租户仅允许一个。') }}</p>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="submit">{{ $t('保存') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { Refresh, Plus, Search, UserFilled } from '@element-plus/icons-vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'
import { ROLE_SOURCE } from '../config/permission-catalog'

const auth = useAuthStore()
const router = useRouter()
const canCreate = computed(() => auth.can('/api/v1/roles', 'POST'))

const roles = ref([])
const loading = ref(false)
const saving = ref(false)
const loadError = ref('')
const requestId = ref('')
const query = ref('')
const showDisabled = ref(true)
const dialogVisible = ref(false)
const editing = ref(false)
const form = reactive({
  name: '', display_name: '', description: '', is_default: false,
  enabled: true, sort_order: 100
})

const visibleRoles = computed(() => {
  const needle = query.value.trim().toLowerCase()
  return roles.value.filter((role) => {
    if (!showDisabled.value && !role.enabled) return false
    if (!needle) return true
    return (role.name + ' ' + (role.display_name || '') + ' ' + (role.description || ''))
      .toLowerCase().includes(needle)
  })
})

function fmt(value) { return formatDateTime(value) }

async function load() {
  loading.value = true
  loadError.value = ''
  requestId.value = ''
  try {
    const res = await api.get(ROLE_SOURCE)
    roles.value = res.items || []
  } catch (err) {
    roles.value = []
    loadError.value = err?.classified?.message || err?.message || t('操作失败')
    requestId.value = err?.requestId || ''
  } finally { loading.value = false }
}

function resetForm(row) {
  Object.assign(form, {
    name: row?.name || '',
    display_name: row?.display_name || '',
    description: row?.description || '',
    is_default: !!row?.is_default,
    enabled: row ? !!row.enabled : true,
    sort_order: row?.sort_order ?? 100
  })
}
function openCreate() {
  if (!canCreate.value) return
  editing.value = false
  resetForm(null)
  dialogVisible.value = true
}
function openEdit(row) {
  editing.value = true
  resetForm(row)
  dialogVisible.value = true
}
function goPermissions(row) {
  router.push({ path: '/permissions', query: { role: row.name } })
}

async function submit() {
  const name = form.name.trim().toLowerCase()
  if (!editing.value && !/^[a-z0-9._-]{1,64}$/.test(name)) {
    notify.warning(t('角色标识仅支持小写字母、数字、点、下划线、连字符'))
    return
  }
  saving.value = true
  const payload = {
    name,
    display_name: form.display_name.trim(),
    description: form.description.trim(),
    is_default: form.is_default,
    enabled: form.enabled,
    sort_order: form.sort_order
  }
  try {
    if (editing.value) await api.put(`/api/v1/roles/${encodeURIComponent(name)}`, payload)
    else await api.post(ROLE_SOURCE, payload)
    notify.success(editing.value ? t('角色设置已保存') : t('角色已创建'))
    dialogVisible.value = false
    await load()
  } catch {
    // request.js 已统一提示，保留弹窗便于修正后重试
  } finally { saving.value = false }
}

async function remove(row) {
  const ok = await notify.confirm(
    t('确认删除角色「{p0}」？该操作不可撤销。', { p0: row.name }),
    t('删除角色'), { type: 'warning' }
  )
  if (!ok) return
  try {
    await api.delete(`/api/v1/roles/${encodeURIComponent(row.name)}`)
    notify.success(t('角色已删除'))
    await load()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Roles', 'delete role failed', { error: String(err) })
  }
}

onMounted(load)
</script>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 4px; }
.head-actions { display: flex; gap: 8px; }
.card { padding: 16px; }
.filter-row { display: flex; flex-wrap: wrap; gap: 14px; align-items: center; }
.filter-count { margin-left: auto; }
.hint { margin: 10px 0 2px; color: var(--fg-muted); font-size: 12px; line-height: 1.6; }
.tag-space { margin-left: 8px; }
.state-block { padding: 46px 0; text-align: center; color: var(--fg-muted); }
.state-block p { margin: 10px 0; }
.form-grid { display: flex; gap: 18px; flex-wrap: wrap; }
.form-grid > * { flex: 1; min-width: 150px; }
</style>
