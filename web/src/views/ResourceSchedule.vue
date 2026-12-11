<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('资源调度') }}</h2>
        <p class="page-subtitle">{{ $t('按服务器与业务实时负载，秒级倾斜 CPU、内存、连接池与读写路由。') }}</p>
      </div>
      <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
    </div>

    <div v-if="loadError" class="card state-block">
      <p>{{ $t('加载失败') }}：{{ loadError }}</p>
      <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
    </div>

    <template v-else>
      <el-row :gutter="16">
        <el-col :xs="12" :sm="6"><div class="stat-card"><div class="stat-content"><div class="stat-value">{{ pct(status.snapshot?.host?.cpu_percent) }}</div><div class="stat-label">{{ $t('CPU 使用率') }}</div></div></div></el-col>
        <el-col :xs="12" :sm="6"><div class="stat-card"><div class="stat-content"><div class="stat-value">{{ pct(status.snapshot?.host?.memory_percent) }}</div><div class="stat-label">{{ $t('内存使用率') }}</div></div></div></el-col>
        <el-col :xs="12" :sm="6"><div class="stat-card"><div class="stat-content"><div class="stat-value">{{ pct(status.snapshot?.host?.disk_io_percent) }}</div><div class="stat-label">{{ $t('磁盘 IO') }}</div></div></div></el-col>
        <el-col :xs="12" :sm="6"><div class="stat-card"><div class="stat-content"><div class="stat-value">{{ pct(status.snapshot?.host?.network_percent) }}</div><div class="stat-label">{{ $t('网络带宽') }}</div></div></div></el-col>
      </el-row>

      <div class="card" v-loading="loading">
        <p>{{ $t('当前特征') }}：{{ status.profile || '-' }} · {{ status.direction || '-' }}</p>
        <p>{{ $t('判定原因') }}：{{ status.reason || '-' }}</p>
        <p>{{ $t('读请求占比') }}：{{ ratio(status.snapshot?.runtime?.read_ratio) }} · {{ $t('写请求占比') }}：{{ ratio(status.snapshot?.runtime?.write_ratio) }}</p>
        <p>{{ $t('平均耗时') }}：{{ num(status.snapshot?.runtime?.avg_latency_ms) }} ms · P95：{{ num(status.snapshot?.runtime?.p95_latency_ms) }} ms</p>
        <p>{{ $t('队列积压') }}：{{ status.snapshot?.runtime?.queue_backlog ?? 0 }}</p>
        <p>{{ $t('当前配额') }}：GOMAXPROCS {{ status.allocation?.gomaxprocs ?? '-' }} · {{ $t('内存上限') }} {{ status.allocation?.memory_limit_mib ?? '-' }} MiB · {{ $t('读连接份额') }} {{ status.allocation?.pool_read_share ?? '-' }}% · {{ $t('写连接份额') }} {{ status.allocation?.pool_write_share ?? '-' }}% · {{ $t('读路由') }} {{ status.allocation?.read_route || '-' }}</p>
      </div>

      <div class="card">
        <h3 class="page-title">{{ $t('模块请求') }}</h3>
        <el-table :data="status.snapshot?.runtime?.modules || []" stripe>
          <el-table-column prop="module" :label="$t('模块')" min-width="120" />
          <el-table-column prop="requests" :label="$t('请求量')" width="100" />
          <el-table-column prop="reads" :label="$t('读请求')" width="100" />
          <el-table-column prop="writes" :label="$t('写请求')" width="100" />
          <el-table-column prop="avg_latency_ms" :label="$t('平均耗时')" width="120" />
        </el-table>
      </div>

      <div class="card">
        <h3 class="page-title">{{ $t('调度日志') }}</h3>
        <el-table :data="logs" stripe>
          <el-table-column prop="created_at" :label="$t('时间')" min-width="170" />
          <el-table-column prop="profile" :label="$t('当前特征')" min-width="140" />
          <el-table-column prop="reason" :label="$t('判定原因')" min-width="220" show-overflow-tooltip />
          <el-table-column :label="$t('效果')" min-width="160">
            <template #default="{ row }">{{ row.effect?.status || '-' }} {{ row.rolled_back ? $t('已回退') : '' }}</template>
          </el-table-column>
          <el-table-column :label="$t('调整内容')" min-width="240" show-overflow-tooltip>
            <template #default="{ row }">{{ (row.applied || []).join('；') }}</template>
          </el-table-column>
        </el-table>
      </div>
    </template>
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import { t } from '../i18n'

const loading = ref(false)
const loadError = ref('')
const status = ref({})
const logs = ref([])
let timer = 0

function pct(v) {
  return `${Number(v || 0).toFixed(1)}%`
}
function ratio(v) {
  return `${(Number(v || 0) * 100).toFixed(1)}%`
}
function num(v) {
  return Number(v || 0).toFixed(1)
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    status.value = await api.get('/api/v1/system/resource-schedule') || {}
    const res = await api.get('/api/v1/system/resource-schedule/logs', { params: { limit: 30 } })
    logs.value = Array.isArray(res?.items) ? res.items : []
  } catch (e) {
    loadError.value = e?.message || t('加载失败')
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  load()
  timer = window.setInterval(load, 2000)
})
onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
})
</script>
