<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('审计与设置') }}</h2>
        <p class="page-subtitle">{{ $t('用户、角色、功能点与授权的每一次变更留痕') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div class="filter-row">
        <el-select v-model="actionFilter" clearable :placeholder="$t('全部动作')" style="width: 210px" @change="applyFilters">
          <el-option v-for="a in ACTION_OPTIONS" :key="a" :label="a" :value="a" />
        </el-select>
        <el-select v-model="targetType" clearable :placeholder="$t('全部目标类型')" style="width: 150px" @change="applyFilters">
          <el-option :label="$t('用户')" value="user" />
          <el-option :label="$t('角色')" value="role" />
          <el-option :label="$t('功能点')" value="permission" />
        </el-select>
        <el-input v-model="targetId" :placeholder="$t('目标 ID')" clearable style="width: 240px" @clear="applyFilters" @keyup.enter="applyFilters" />
        <el-select v-model="limit" style="width: 120px" @change="applyFilters">
          <el-option v-for="n in [20, 50, 100, 200]" :key="n" :label="`${n} ${$t('条')}`" :value="n" />
        </el-select>
        <el-button size="small" @click="applyFilters">{{ $t('查询') }}</el-button>
        <el-button size="small" @click="clearFilters">{{ $t('清空筛选') }}</el-button>
        <span class="small muted filter-count">{{ $t('本页') }} {{ items.length }} {{ $t('条') }}</span>
      </div>
      <p class="hint">{{ $t('审计记录由后端在设置变更事务内写入，含变更前后快照；页面仅展示摘要，不展示密码或令牌。') }}</p>

      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <p v-if="requestId" class="small">{{ $t('关联 ID') }}：{{ requestId }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>

      <template v-else>
        <el-table :data="items" stripe style="margin-top: 12px">
          <el-table-column :label="$t('时间')" width="175">
            <template #default="{ row }">{{ fmt(row.created_at) }}</template>
          </el-table-column>
          <el-table-column prop="action" :label="$t('动作')" min-width="160" show-overflow-tooltip />
          <el-table-column :label="$t('结果')" width="90" align="center">
            <template #default="{ row }">
              <el-tag size="small" :type="row.result === 'success' ? 'success' : 'danger'" effect="light">
                {{ row.result === 'success' ? $t('成功') : $t('失败') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('操作人')" width="140">
            <template #default="{ row }">{{ row.actor_username || row.actor_id || '—' }}</template>
          </el-table-column>
          <el-table-column :label="$t('目标')" min-width="180" show-overflow-tooltip>
            <template #default="{ row }">{{ row.target_type ? `${row.target_type}: ${row.target_id}` : '—' }}</template>
          </el-table-column>
          <el-table-column prop="reason" :label="$t('说明')" min-width="180" show-overflow-tooltip />
          <el-table-column :label="$t('关联 ID')" width="150" show-overflow-tooltip>
            <template #default="{ row }">{{ row.request_id || '—' }}</template>
          </el-table-column>
        </el-table>

        <div v-if="!loading && !items.length" class="state-block">
          <el-icon size="42" style="color: var(--border-strong)"><Document /></el-icon>
          <p>{{ $t('暂无审计记录') }}</p>
        </div>
        <p v-if="hasMore" class="hint">{{ $t('还有更多记录，请缩小筛选范围或增大每页条数。') }}</p>
      </template>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Refresh, Document } from '@element-plus/icons-vue'
import { t } from '../i18n'
import api from '../utils/request'
import { formatDateTime } from '../utils/datetime'

const ACTION_OPTIONS = [
  'admin.role.create', 'admin.role.update', 'admin.role.delete', 'admin.role.permissions',
  'admin.permission.update', 'admin.user.update', 'admin.user.password', 'admin.user.roles',
  'authz.role.grant', 'authz.role.revoke', 'authz.permission.grant', 'authz.permission.revoke'
]

const route = useRoute()
const router = useRouter()
const items = ref([])
const loading = ref(false)
const loadError = ref('')
const requestId = ref('')
const hasMore = ref(false)
const actionFilter = ref(String(route.query.action || ''))
const targetType = ref(String(route.query.target_type || ''))
const targetId = ref(String(route.query.target_id || ''))
const limit = ref(50)

function fmt(value) { return formatDateTime(value) }
function syncUrl() {
  const query = { ...route.query }
  const set = (name, value) => { if (value) query[name] = value; else delete query[name] }
  set('action', actionFilter.value)
  set('target_type', targetType.value)
  set('target_id', targetId.value)
  router.replace({ query })
}

async function load() {
  loading.value = true
  loadError.value = ''
  requestId.value = ''
  try {
    const params = { limit: limit.value }
    if (actionFilter.value) params.action = actionFilter.value
    if (targetType.value) params.target_type = targetType.value
    if (targetId.value) params.target_id = targetId.value
    const res = await api.get('/api/v1/audit-logs', { params })
    items.value = res.items || []
    hasMore.value = !!res.has_more
  } catch (err) {
    items.value = []
    hasMore.value = false
    loadError.value = err?.classified?.message || err?.message || t('操作失败')
    requestId.value = err?.requestId || ''
  } finally { loading.value = false }
}

function applyFilters() { syncUrl(); load() }
function clearFilters() {
  actionFilter.value = ''
  targetType.value = ''
  targetId.value = ''
  applyFilters()
}

onMounted(load)
</script>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 4px; }
.head-actions { display: flex; gap: 8px; }
.card { padding: 16px; }
.filter-row { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.filter-count { margin-left: auto; }
.hint { margin: 10px 0 2px; color: var(--fg-muted); font-size: 12px; line-height: 1.6; }
.state-block { padding: 46px 0; text-align: center; color: var(--fg-muted); }
.state-block p { margin: 10px 0; }
</style>
