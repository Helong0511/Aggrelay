<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('文件中心') }}</h2>
        <p class="page-subtitle">{{ $t('流式上传 · 秒传检测 · 回收站恢复') }}</p>
      </div>
      <div class="head-actions">
        <el-upload v-if="canUpload" :show-file-list="false" :before-upload="beforeUpload" :http-request="doUpload">
          <el-button type="primary" :loading="uploading"><el-icon><Upload /></el-icon>{{ $t('上传文件') }}</el-button>
        </el-upload>
        <el-button @click="reload" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card">
      <div class="filter-row">
        <el-input v-model="q" :placeholder="$t('搜索文件名')" clearable style="width:240px" :prefix-icon="Search" @clear="reload" @keyup.enter="reload" />
        <el-select v-model="statusFilter" style="width:140px" @change="reload">
          <el-option :label="$t('正常文件')" value="active" />
          <el-option :label="$t('回收站')" value="deleted" />
        </el-select>
        <el-button @click="reload"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
        <span class="small muted" style="margin-left:auto">{{ $t('本页') }} {{ items.length }} {{ $t('条') }}</span>
      </div>

      <el-table v-loading="loading" :data="items" stripe style="margin-top:12px">
        <el-table-column prop="file_name" :label="$t('文件名')" min-width="260">
          <template #default="{ row }">
            <span style="font-weight:500">{{ row.file_name }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('大小')" width="110">
          <template #default="{ row }">{{ fmtSize(row.size_bytes) }}</template>
        </el-table-column>
        <el-table-column :label="$t('状态')" width="100">
          <template #default="{ row }">
            <el-tag size="small" :type="row.status === 'deleted' ? 'danger' : 'success'" effect="light">
              {{ row.status === 'deleted' ? $t('已删除') : $t('正常') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('创建时间')" width="180">
          <template #default="{ row }">{{ fmt(row.created_at) }}</template>
        </el-table-column>
        <el-table-column :label="$t('操作')" width="220" fixed="right">
          <template #default="{ row }">
            <template v-if="row.status !== 'deleted'">
              <el-button link type="primary" size="small" @click="download(row)"><el-icon><Download /></el-icon>{{ $t('下载') }}</el-button>
              <el-button v-if="canDelete" link type="danger" size="small" @click="del(row)"><el-icon><Delete /></el-icon>{{ $t('删除') }}</el-button>
            </template>
            <template v-else>
              <el-button v-if="canDelete" link type="success" size="small" @click="restore(row)"><el-icon><RefreshLeft /></el-icon>{{ $t('恢复') }}</el-button>
            </template>
          </template>
        </el-table-column>
      </el-table>

      <div v-if="!loading && !items.length" style="text-align:center;padding:60px 0;color:var(--fg-muted)">
        <el-icon size="48" style="color:var(--border-strong)"><Folder /></el-icon>
        <p style="margin-top:12px">{{ statusFilter === 'deleted' ? $t('回收站为空') : $t('暂无文件') }}</p>
      </div>

      <div class="pager" v-if="hasPrev || hasNext">
        <el-button :disabled="!hasPrev || loading" @click="goPrev">{{ $t('上一页') }}</el-button>
        <el-button :disabled="!hasNext || loading" @click="goNext">{{ $t('下一页') }}</el-button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { t } from '../i18n'
import { ref, computed, onMounted } from 'vue'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { Search, Upload, Refresh, Download, Delete, RefreshLeft, Folder } from '@element-plus/icons-vue'
import api, { downloadWithAuth } from '../utils/request'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const canUpload = computed(() => auth.can('/api/v1/files', 'POST'))
const canDelete = computed(() => auth.can('/api/v1/files', 'DELETE'))

// 后端配置是唯一事实源；旧会话尚未刷新 /auth/me 时回退到 100 MiB。
const DEFAULT_MAX_UPLOAD_BYTES = 100 * 1024 * 1024
const maxUploadBytes = computed(() => {
  const value = Number(auth.user?.max_upload_bytes)
  return Number.isFinite(value) && value > 0 ? value : DEFAULT_MAX_UPLOAD_BYTES
})

const loading = ref(false)
const uploading = ref(false)
const items = ref([])
const q = ref('')
const statusFilter = ref('active')
const nextCursor = ref('')
const pageCursors = ref([''])
const keepAliveHook = ref(0)

const hasPrev = computed(() => pageCursors.value.length > 1)
const hasNext = computed(() => !!nextCursor.value)

function fmt(v) { return formatDateTime(v) }
function fmtSize(b) {
  if (!b) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0; while (b >= 1024 && i < u.length - 1) { b /= 1024; i++ }
  return `${b.toFixed(b < 10 && i > 0 ? 2 : 1)} ${u[i]}`
}

function beforeUpload(file) {
  if (file.size > maxUploadBytes.value) {
    notify.error(t('文件超过 {p0} 上限（当前 {p1}），请压缩后重试', {
      p0: fmtSize(maxUploadBytes.value), p1: fmtSize(file.size)
    }))
    return false
  }
  uploading.value = true
  return true
}

async function doUpload({ file }) {
  try {
    const fd = new FormData()
    fd.append('file', file)
    await api.post('/api/v1/files', fd, { headers: { 'Content-Type': 'multipart/form-data' } })
    notify.success(t('「{p0}」上传成功', { p0: file.name }))
    reload()
  } catch {
    // 错误提示由 request 拦截器统一处理
  } finally {
    uploading.value = false
  }
}

async function load(cursor) {
  loading.value = true
  try {
    const params = { limit: 20, status: statusFilter.value }
    if (cursor) params.cursor = cursor
    if (q.value) params.file_name = q.value
    const res = await api.get('/api/v1/files', { params })
    items.value = res.items || []
    nextCursor.value = res.next_cursor || ''
  } catch {
    items.value = []
    nextCursor.value = ''
  } finally { loading.value = false }
}

function reload() {
  pageCursors.value = ['']
  load('')
}

function goNext() {
  if (!nextCursor.value) return
  pageCursors.value.push(nextCursor.value)
  load(nextCursor.value)
}

function goPrev() {
  if (pageCursors.value.length <= 1) return
  pageCursors.value.pop()
  load(pageCursors.value[pageCursors.value.length - 1])
}

async function download(row) {
  try {
    await downloadWithAuth(`/api/v1/files/${row.id}`, row.file_name)
  } catch { notify.error(t('下载失败')) }
}

async function del(row) {
  const ok = await notify.confirm(t('删除文件「{p0}」？文件将进入回收站。', { p0: row.file_name }), t('删除文件'), { type: 'warning' })
  if (!ok) return
  try {
    await api.delete(`/api/v1/files/${row.id}`)
    notify.success(t('已移入回收站'))
    reload()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Files', 'delete file failed', { error: String(err) })
  }
}

async function restore(row) {
  try {
    await api.post(`/api/v1/files/${row.id}/restore`)
    notify.success(t('「{p0}」已恢复', { p0: row.file_name }))
    reload()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Files', 'restore file failed', { error: String(err) })
  }
}

onMounted(reload)
</script>

<script>
export default { components: { Search, Upload, Refresh, Download, Delete, RefreshLeft, Folder } }
</script>

<style scoped>
.page-head { display:flex; justify-content:space-between; align-items:flex-start; margin-bottom:4px }
.head-actions { display:flex; gap:8px; align-items:center }
.filter-row { display:flex; gap:12px; align-items:center }
.pager { display:flex; justify-content:flex-end; gap:8px; margin-top:16px }
</style>
