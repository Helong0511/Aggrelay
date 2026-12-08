<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('定时任务') }}</h2>
        <p class="page-subtitle">{{ $t('统一查看与启停 Cron 任务；处理器必须在服务端白名单注册，禁止执行未审核命令。') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>
      <el-table v-else :data="items" stripe>
        <el-table-column prop="job_key" :label="$t('任务标识')" min-width="200">
          <template #default="{ row }"><code>{{ row.job_key }}</code></template>
        </el-table-column>
        <el-table-column prop="name" :label="$t('名称')" min-width="140" />
        <el-table-column prop="cron_expr" :label="$t('Cron 表达式')" width="140" />
        <el-table-column prop="handler_key" :label="$t('处理器')" min-width="180" show-overflow-tooltip />
        <el-table-column :label="$t('状态')" width="90" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="row.enabled ? 'success' : 'info'">{{ row.enabled ? $t('启用') : $t('停用') }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('操作')" width="220" fixed="right">
          <template #default="{ row }">
            <el-button
              v-permission="{ object: '/api/v1/scheduler/jobs', action: 'PUT' }"
              link type="primary" @click="toggle(row)"
            >{{ row.enabled ? $t('停用') : $t('启用') }}</el-button>
            <el-button
              v-permission="{ object: '/api/v1/scheduler/jobs', action: 'POST' }"
              link type="warning"
              @click="trigger(row)"
            >{{ $t('立即执行') }}</el-button>
            <el-button link @click="showRuns(row)">{{ $t('执行记录') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-drawer v-model="runsVisible" :title="$t('执行记录')" size="40%">
      <el-table :data="runs" v-loading="runsLoading" stripe>
        <el-table-column prop="started_at" :label="$t('开始时间')" min-width="170" />
        <el-table-column prop="status" :label="$t('状态')" width="100" />
        <el-table-column prop="error_message" :label="$t('错误')" min-width="180" show-overflow-tooltip />
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import { t } from '../i18n'

const loading = ref(false)
const loadError = ref('')
const items = ref([])
const runsVisible = ref(false)
const runsLoading = ref(false)
const runs = ref([])

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await api.get('/api/v1/scheduler/jobs')
    items.value = Array.isArray(res?.items) ? res.items : []
  } catch (e) {
    loadError.value = e?.message || t('加载失败')
  } finally {
    loading.value = false
  }
}

async function toggle(row) {
  try {
    await api.put(`/api/v1/scheduler/jobs/${encodeURIComponent(row.job_key)}`, { enabled: !row.enabled })
    ElMessage.success(t('已保存'))
    await load()
  } catch (e) {
    ElMessage.error(e?.message || t('保存失败'))
  }
}

async function trigger(row) {
  try {
    await ElMessageBox.confirm(t('确认立即执行该定时任务？'), t('危险操作确认'), { type: 'warning' })
    await api.post(`/api/v1/scheduler/jobs/${encodeURIComponent(row.job_key)}/run`)
    ElMessage.success(t('已触发'))
  } catch (e) {
    if (e === 'cancel' || e === 'close') return
    ElMessage.error(e?.message || t('执行失败'))
  }
}

async function showRuns(row) {
  runsVisible.value = true
  runsLoading.value = true
  try {
    const res = await api.get(`/api/v1/scheduler/jobs/${encodeURIComponent(row.job_key)}/runs`)
    runs.value = Array.isArray(res?.items) ? res.items : []
  } catch (e) {
    ElMessage.error(e?.message || t('加载失败'))
  } finally {
    runsLoading.value = false
  }
}

onMounted(load)
</script>
