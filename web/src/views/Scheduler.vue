<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('定时任务') }}</h2>
        <p class="page-subtitle">{{ $t('统一查看与启停 Cron 任务；处理器必须在服务端白名单注册，禁止执行未审核命令。') }}</p>
      </div>
      <div class="head-actions">
        <el-button
          v-permission="{ object: '/api/v1/scheduler/jobs', action: 'POST' }"
          type="primary"
          @click="openCreate"
        >{{ $t('新建任务') }}</el-button>
        <el-button @click="load" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>
      <el-table v-else :data="items" stripe>
        <el-table-column prop="job_key" :label="$t('任务标识')" min-width="180">
          <template #default="{ row }"><code>{{ row.job_key }}</code></template>
        </el-table-column>
        <el-table-column prop="name" :label="$t('名称')" min-width="120" />
        <el-table-column prop="cron_expr" :label="$t('Cron 表达式')" width="130" />
        <el-table-column prop="handler_key" :label="$t('处理器')" min-width="180" show-overflow-tooltip />
        <el-table-column :label="$t('超时(秒)')" width="90" align="center">
          <template #default="{ row }">{{ row.timeout_seconds }}</template>
        </el-table-column>
        <el-table-column :label="$t('状态')" width="90" align="center">
          <template #default="{ row }">
            <el-tag size="small" :type="row.enabled ? 'success' : 'info'">{{ row.enabled ? $t('启用') : $t('停用') }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('操作')" width="300" fixed="right">
          <template #default="{ row }">
            <el-button
              v-permission="{ object: '/api/v1/scheduler/jobs', action: 'PUT' }"
              link type="primary" @click="openEdit(row)"
            >{{ $t('编辑') }}</el-button>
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
            <el-button
              v-if="!isProtected(row.job_key)"
              v-permission="{ object: '/api/v1/scheduler/jobs', action: 'DELETE' }"
              link type="danger" @click="remove(row)"
            >{{ $t('删除') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-dialog
      v-model="dialogVisible"
      :title="editing ? $t('编辑任务') : $t('新建任务')"
      width="520px"
      destroy-on-close
    >
      <el-form :model="form" label-width="110px">
        <el-form-item :label="$t('任务标识')" required>
          <el-input v-model="form.job_key" :disabled="editing" maxlength="64" placeholder="system.demo.cleanup" />
        </el-form-item>
        <el-form-item :label="$t('名称')" required>
          <el-input v-model="form.name" maxlength="128" />
        </el-form-item>
        <el-form-item :label="$t('Cron 表达式')" required>
          <el-input v-model="form.cron_expr" maxlength="128" placeholder="*/5 * * * *" />
        </el-form-item>
        <el-form-item :label="$t('处理器')" required>
          <el-select v-model="form.handler_key" filterable style="width:100%" :placeholder="$t('选择白名单处理器')">
            <el-option v-for="h in handlers" :key="h.handler_key" :label="h.handler_key" :value="h.handler_key" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('超时(秒)')">
          <el-input-number v-model="form.timeout_seconds" :min="1" :max="86400" />
        </el-form-item>
        <el-form-item :label="$t('最大重试')">
          <el-input-number v-model="form.max_retries" :min="0" :max="20" />
        </el-form-item>
        <el-form-item :label="$t('启用')">
          <el-switch v-model="form.enabled" />
        </el-form-item>
        <el-form-item :label="$t('说明')">
          <el-input v-model="form.description" type="textarea" :rows="2" maxlength="500" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" @click="save">{{ $t('保存') }}</el-button>
      </template>
    </el-dialog>

    <el-drawer v-model="runsVisible" :title="$t('执行记录')" size="40%">
      <el-table :data="runs" v-loading="runsLoading" stripe>
        <el-table-column prop="started_at" :label="$t('开始时间')" min-width="160" />
        <el-table-column prop="finished_at" :label="$t('结束时间')" min-width="160" />
        <el-table-column prop="status" :label="$t('状态')" width="90" />
        <el-table-column prop="attempt" :label="$t('尝试')" width="70" align="center" />
        <el-table-column prop="node_id" :label="$t('节点')" min-width="100" show-overflow-tooltip />
        <el-table-column prop="error_message" :label="$t('错误')" min-width="160" show-overflow-tooltip />
      </el-table>
    </el-drawer>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Refresh } from '@element-plus/icons-vue'
import api from '../utils/request'
import { t } from '../i18n'

const loading = ref(false)
const loadError = ref('')
const items = ref([])
const handlers = ref([])
const runsVisible = ref(false)
const runsLoading = ref(false)
const runs = ref([])
const dialogVisible = ref(false)
const editing = ref(false)
const saving = ref(false)
const form = reactive({
  job_key: '',
  name: '',
  cron_expr: '0 * * * *',
  handler_key: '',
  timeout_seconds: 60,
  max_retries: 0,
  enabled: false,
  description: '',
})

function isProtected(jobKey) {
  return String(jobKey || '').startsWith('system.')
}

function resetForm() {
  form.job_key = ''
  form.name = ''
  form.cron_expr = '0 * * * *'
  form.handler_key = handlers.value[0]?.handler_key || ''
  form.timeout_seconds = 60
  form.max_retries = 0
  form.enabled = false
  form.description = ''
}

async function loadHandlers() {
  try {
    const res = await api.get('/api/v1/scheduler/handlers')
    handlers.value = Array.isArray(res?.items) ? res.items : []
  } catch {
    handlers.value = []
  }
}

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

async function openCreate() {
  editing.value = false
  if (!handlers.value.length) await loadHandlers()
  resetForm()
  dialogVisible.value = true
}

function openEdit(row) {
  editing.value = true
  form.job_key = row.job_key
  form.name = row.name
  form.cron_expr = row.cron_expr
  form.handler_key = row.handler_key
  form.timeout_seconds = row.timeout_seconds || 60
  form.max_retries = row.max_retries || 0
  form.enabled = !!row.enabled
  form.description = row.description || ''
  dialogVisible.value = true
}

async function save() {
  if (!form.job_key || !form.name || !form.cron_expr || !form.handler_key) {
    ElMessage.warning(t('请填写必填项'))
    return
  }
  saving.value = true
  try {
    if (editing.value) {
      await api.put(`/api/v1/scheduler/jobs/${encodeURIComponent(form.job_key)}`, {
        name: form.name,
        cron_expr: form.cron_expr,
        handler_key: form.handler_key,
        enabled: form.enabled,
        timeout_seconds: form.timeout_seconds,
        max_retries: form.max_retries,
        description: form.description,
      })
    } else {
      await api.post('/api/v1/scheduler/jobs', {
        job_key: form.job_key,
        name: form.name,
        cron_expr: form.cron_expr,
        handler_key: form.handler_key,
        enabled: form.enabled,
        timeout_seconds: form.timeout_seconds,
        max_retries: form.max_retries,
        description: form.description,
      })
    }
    ElMessage.success(t('已保存'))
    dialogVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(e?.message || t('保存失败'))
  } finally {
    saving.value = false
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

async function remove(row) {
  try {
    await ElMessageBox.confirm(
      t('确认删除定时任务「{p0}」？执行记录将一并删除。', { p0: row.job_key }),
      t('危险操作确认'),
      { type: 'warning' },
    )
    await api.delete(`/api/v1/scheduler/jobs/${encodeURIComponent(row.job_key)}`)
    ElMessage.success(t('已删除'))
    await load()
  } catch (e) {
    if (e === 'cancel' || e === 'close') return
    ElMessage.error(e?.message || t('删除失败'))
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

onMounted(async () => {
  await Promise.all([load(), loadHandlers()])
})
</script>
