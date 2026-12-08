<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('控制台') }}</h2>
        <p class="page-subtitle">{{ $t('资源概览 · 最近活动') }}</p>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
    </div>

    <!-- 扩展能力统计：无权限时不请求、不展示，避免控制台噪音 -->
    <el-row v-if="showExtensionStats" :gutter="16">
      <el-col v-if="canFiles" :xs="24" :sm="12" :md="6">
        <div class="stat-card">
          <div class="stat-icon files"><el-icon :size="24"><FolderOpened /></el-icon></div>
          <div class="stat-content">
            <div class="stat-value">{{ stats.files }}</div>
            <div class="stat-label">{{ $t('最近文件') }}</div>
          </div>
        </div>
      </el-col>
      <el-col v-if="canTasks" :xs="24" :sm="12" :md="6">
        <div class="stat-card">
          <div class="stat-icon tasks"><el-icon :size="24"><List /></el-icon></div>
          <div class="stat-content">
            <div class="stat-value">{{ stats.tasks }}</div>
            <div class="stat-label">{{ $t('近期任务') }}{{ typeof stats.tasks === 'number' ? $t('（近 100 条内）') : '' }}</div>
          </div>
        </div>
      </el-col>
      <el-col v-if="canTasks" :xs="24" :sm="12" :md="6">
        <div class="stat-card">
          <div class="stat-icon pending"><el-icon :size="24"><Clock /></el-icon></div>
          <div class="stat-content">
            <div class="stat-value">{{ stats.pending }}</div>
            <div class="stat-label">{{ $t('待处理任务') }}</div>
          </div>
        </div>
      </el-col>
      <el-col v-if="canNotifications" :xs="24" :sm="12" :md="6">
        <div class="stat-card">
          <div class="stat-icon notifs"><el-icon :size="24"><Bell /></el-icon></div>
          <div class="stat-content">
            <div class="stat-value">{{ stats.unread }}</div>
            <div class="stat-label">{{ $t('未读通知') }}</div>
          </div>
        </div>
      </el-col>
    </el-row>

    <!-- Health + Recent -->
    <el-row :gutter="16" :style="showExtensionStats ? 'margin-top:16px' : undefined">
      <el-col :md="canFiles ? 8 : 24">
        <div class="card">
          <div class="card-title">{{ $t('🩺 服务健康') }}</div>
          <div style="margin-top:12px">
            <div class="health-row">
              <span>POSTgreSQL</span>
              <span class="mono"><span class="dot pg"></span>{{ health.postgres }}</span>
            </div>
            <div class="health-row">
              <span>REDIS</span>
              <span class="mono"><span class="dot redis"></span>{{ health.redis }}</span>
            </div>
            <div class="health-row">
              <span>API LATENCY</span>
              <span class="mono">{{ health.latency }}ms</span>
            </div>
            <div class="health-row">
              <span>UPTIME</span>
              <span class="mono">{{ health.uptime }}</span>
            </div>
          </div>
        </div>
      </el-col>

      <el-col v-if="canFiles" :md="16">
        <div class="card">
          <div class="card-head">
            <span class="card-title">{{ $t('📁 最近文件') }}</span>
            <el-link type="primary" :underline="false" @click="$router.push('/files')">{{ $t('查看全部 →') }}</el-link>
          </div>
          <el-table :data="recentFiles" size="small" stripe v-loading="loading">
            <el-table-column prop="file_name" :label="$t('文件名')" min-width="220">
              <template #default="{ row }">
                <span class="mono small">{{ row.file_name }}</span>
              </template>
            </el-table-column>
            <el-table-column :label="$t('大小')" width="100">
              <template #default="{ row }">{{ fmtSize(row.size_bytes) }}</template>
            </el-table-column>
            <el-table-column :label="$t('创建时间')" width="170">
              <template #default="{ row }">{{ fmt(row.created_at) }}</template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!loading && !recentFiles.length" :description="$t('暂无文件')" :image-size="60" style="margin-top:12px" />
        </div>
      </el-col>
    </el-row>
  </div>
</template>

<script setup>
import { computed, ref, onMounted } from 'vue'
import { Refresh, FolderOpened, List, Clock, Bell } from '@element-plus/icons-vue'
import api from '../utils/request'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const canFiles = computed(() => auth.can('/api/v1/files', 'GET'))
const canTasks = computed(() => auth.can('/api/v1/tasks', 'GET'))
const canNotifications = computed(() => auth.can('/api/v1/notifications', 'GET'))
const showExtensionStats = computed(() => canFiles.value || canTasks.value || canNotifications.value)

const loading = ref(false)
const stats = ref({ files: 0, tasks: 0, pending: 0, unread: 0 })
const recentFiles = ref([])
const health = ref({ postgres: 'ok', redis: 'ok', latency: 0, uptime: '—' })

async function load() {
  loading.value = true
  const start = Date.now()
  try {
    const requests = []
    if (canFiles.value) {
      requests.push(api.get('/api/v1/files', { params: { limit: 5 } }).catch(() => ({ items: [] })))
    } else {
      requests.push(Promise.resolve(null))
    }
    if (canTasks.value) {
      requests.push(api.get('/api/v1/tasks', { params: { limit: 100 } }).catch(() => ({ items: [] })))
      requests.push(api.get('/api/v1/tasks', { params: { limit: 100, status: 'pending' } }).catch(() => ({ items: [] })))
    } else {
      requests.push(Promise.resolve(null), Promise.resolve(null))
    }
    if (canNotifications.value) {
      requests.push(api.get('/api/v1/notifications', { params: { limit: 1 } }).catch(() => ({ items: [], unread_count: 0 })))
    } else {
      requests.push(Promise.resolve(null))
    }

    const [files, tasks, pendingTasks, notifs] = await Promise.all(requests)
    // 后端列表为键集游标分页、无总数接口，统计展示「近 100 条」口径，超出显示 100+。
    if (tasks) {
      stats.value.tasks = (tasks.items || []).length >= 100 ? '100+' : (tasks.items || []).length
    }
    if (pendingTasks) {
      stats.value.pending = (pendingTasks.items || []).length >= 100 ? '100+' : (pendingTasks.items || []).length
    }
    if (notifs) {
      stats.value.unread = notifs.unread_count ?? 0
    }
    if (files) {
      stats.value.files = (files.items || []).length
      recentFiles.value = files.items || []
    } else {
      recentFiles.value = []
    }

    // 就绪检查：/readyz 返回 {status, checks:[{name,status,latencyMs}]}，无 uptime 概念。
    health.value.latency = Date.now() - start
    try {
      const rd = await api.get('/readyz')
      const byName = {}
      for (const c of rd?.checks || []) byName[c.name] = c
      const pick = (...names) => {
        for (const n of names) if (byName[n]) return byName[n].status
        return 'unknown'
      }
      const state = (s) => (s === 'ok' ? 'ok' : s === 'degraded' ? 'warn' : 'down')
      health.value.postgres = state(pick('postgres', 'database', 'db'))
      health.value.redis = state(pick('redis', 'cache'))
    } catch {
      health.value.postgres = 'unknown'
      health.value.redis = 'unknown'
    }
  } finally { loading.value = false }
}

function fmt(v) { return formatDateTime(v) }
function fmtSize(b) {
  if (!b) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0; while (b >= 1024 && i < u.length - 1) { b /= 1024; i++ }
  return `${b.toFixed(b < 10 && i > 0 ? 2 : 1)} ${u[i]}`
}

onMounted(load)
</script>

<script>
export default { components: { Refresh, FolderOpened, List, Clock, Bell } }
</script>

<style scoped>
.stat-card {
  background: var(--bg-panel);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 18px;
  display: flex;
  align-items: center;
  gap: 14px;
  box-shadow: var(--shadow-sm);
}
.stat-icon {
  width: 44px; height: 44px; border-radius: 10px;
  display: grid; place-items: center;
  flex-shrink: 0;
}
.stat-icon.files { background: rgba(22,119,255,.1); color: var(--primary) }
.stat-icon.tasks { background: rgba(124,58,237,.1); color: #7c3aed }
.stat-icon.pending { background: rgba(217,119,6,.1); color: var(--warning) }
.stat-icon.notifs { background: rgba(22,163,74,.1); color: var(--success) }
.stat-content { flex: 1; min-width: 0 }
.stat-value { font-size: 26px; font-weight: 600; color: var(--fg-primary); line-height: 1.2 }
.stat-label { font-size: 12px; color: var(--fg-muted); margin-top: 2px }

.health-row { display:flex; justify-content:space-between; align-items:center; padding:9px 0; border-bottom:1px solid var(--border); font-size:13px }
.health-row:last-child { border-bottom: none }
.dot { width:8px; height:8px; border-radius:50%; display:inline-block; margin-right:6px }
.dot.pg { background: var(--success) }
.dot.redis { background: var(--warning) }
</style>
