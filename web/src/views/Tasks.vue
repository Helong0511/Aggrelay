<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('任务中心') }}</h2>
        <p class="page-subtitle">{{ $t('创建 · 回执 · 验收 · 驳回 · 取消') }}</p>
      </div>
      <div class="head-actions">
        <el-button v-if="canWrite" type="primary" @click="openCreate"><el-icon><Plus /></el-icon>{{ $t('创建任务') }}</el-button>
        <el-button @click="reload" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card">
      <div class="filter-row">
        <el-input v-model="q" :placeholder="$t('搜索任务标题')" clearable style="width:240px" :prefix-icon="Search" @clear="reload" @keyup.enter="reload" />
        <el-select v-model="statusFilter" :placeholder="$t('全部状态')" clearable style="width:150px" @change="reload">
          <el-option :label="$t('待处理')" value="pending" />
          <el-option :label="$t('待验收')" value="submitted" />
          <el-option :label="$t('已完成')" value="accepted" />
          <el-option :label="$t('已驳回')" value="rejected" />
          <el-option :label="$t('已取消')" value="canceled" />
        </el-select>
        <el-button @click="reload"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
        <span class="small muted" style="margin-left:auto">{{ $t('本页') }} {{ items.length }} {{ $t('条') }}</span>
      </div>

      <el-table v-loading="loading" :data="items" stripe style="margin-top:12px">
        <el-table-column prop="title" :label="$t('任务标题')" min-width="240">
          <template #default="{ row }">
            <span style="font-weight:500">{{ row.title }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('状态')" width="110">
          <template #default="{ row }">
            <el-tag :type="statusColor(row.status)" effect="light">{{ statusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="$t('创建人')" width="140">
          <template #default="{ row }">{{ userName(row.creator_user_id) }}</template>
        </el-table-column>
        <el-table-column :label="$t('负责人')" width="140">
          <template #default="{ row }">{{ userName(row.assignee_user_id) }}</template>
        </el-table-column>
        <el-table-column :label="$t('截止时间')" width="180">
          <template #default="{ row }">
            <span :class="{ overdue: isOverdue(row.due_at) && !isTerminal(row.status) }">
              {{ fmt(row.due_at) || '—' }}
            </span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('操作')" width="260" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="openDetail(row)"><el-icon><View /></el-icon>{{ $t('详情') }}</el-button>
            <el-button v-if="canReceipt(row)" link type="warning" size="small" @click="receipt(row)"><el-icon><EditPen /></el-icon>{{ $t('回执') }}</el-button>
            <el-button v-if="canReview(row)" link type="success" size="small" @click="accept(row)"><el-icon><CircleCheck /></el-icon>{{ $t('验收') }}</el-button>
            <el-button v-if="canReview(row)" link type="danger" plain size="small" @click="reject(row)"><el-icon><CircleClose /></el-icon>{{ $t('驳回') }}</el-button>
            <el-button v-if="canCancel(row)" link type="danger" size="small" @click="cancel(row)"><el-icon><CircleClose /></el-icon>{{ $t('取消') }}</el-button>
          </template>
        </el-table-column>
      </el-table>

      <div v-if="!loading && !items.length" style="text-align:center;padding:60px 0;color:var(--fg-muted)">
        <el-icon size="48" style="color:var(--border-strong)"><List /></el-icon>
        <p style="margin-top:12px">{{ $t('暂无任务') }}</p>
      </div>

      <div class="pager" v-if="hasPrev || hasNext">
        <el-button :disabled="!hasPrev || loading" @click="goPrev">{{ $t('上一页') }}</el-button>
        <el-button :disabled="!hasNext || loading" @click="goNext">{{ $t('下一页') }}</el-button>
      </div>
    </div>

    <!-- Create dialog -->
    <el-dialog v-model="createVisible" :title="$t('创建任务')" width="560px" :close-on-click-modal="false">
      <el-form :model="form" label-width="90px">
        <el-form-item :label="$t('标题')">
          <el-input v-model="form.title" maxlength="80" show-word-limit :placeholder="$t('必填')" />
        </el-form-item>
        <el-form-item :label="$t('描述')">
          <el-input v-model="form.description" type="textarea" :rows="3" maxlength="1300" show-word-limit />
        </el-form-item>
        <el-form-item :label="$t('负责人')">
          <el-select v-model="form.assignee_user_id" filterable clearable :placeholder="$t('选择负责人')" style="width:100%">
            <el-option v-for="u in users" :key="u.id" :label="u.username" :value="u.id" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('截止日期')"><el-date-picker v-model="form.due_at" type="datetime" :placeholder="$t('可选')" style="width:100%" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" @click="create" :loading="creating">{{ $t('创建') }}</el-button>
      </template>
    </el-dialog>

    <!-- Receipt dialog -->
    <el-dialog v-model="receiptVisible" :title="$t('提交回执')" width="480px" :close-on-click-modal="false">
      <el-input v-model="receiptText" type="textarea" :rows="4" maxlength="1300" show-word-limit :placeholder="$t('描述完成情况、遇到的问题等')" />
      <template #footer>
        <el-button @click="receiptVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" @click="submitReceipt" :loading="submitting">{{ $t('提交') }}</el-button>
      </template>
    </el-dialog>

    <!-- Detail dialog -->
    <el-dialog v-model="detailVisible" :title="detailTask?.title || $t('任务详情')" width="640px">
      <el-descriptions :column="2" border v-if="detailTask">
        <el-descriptions-item :label="$t('状态')"><el-tag :type="statusColor(detailTask.status)" size="small">{{ statusLabel(detailTask.status) }}</el-tag></el-descriptions-item>
        <el-descriptions-item :label="$t('截止时间')">{{ fmt(detailTask.due_at) || '—' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('创建人')">{{ userName(detailTask.creator_user_id) }}</el-descriptions-item>
        <el-descriptions-item :label="$t('负责人')">{{ userName(detailTask.assignee_user_id) }}</el-descriptions-item>
        <el-descriptions-item :label="$t('描述')" :span="2">{{ detailTask.description || $t('（无）') }}</el-descriptions-item>
        <el-descriptions-item :label="$t('创建时间')">{{ fmt(detailTask.created_at) }}</el-descriptions-item>
        <el-descriptions-item :label="$t('更新时间')">{{ fmt(detailTask.updated_at) }}</el-descriptions-item>
      </el-descriptions>
      <div class="receipt-head">{{ $t('回执记录（') }}{{ detailReceipts.length }}）</div>
      <el-empty v-if="!detailReceipts.length" :description="$t('暂无回执')" :image-size="60" />
      <div v-for="r in detailReceipts" :key="r.id" class="receipt-item">
        <div class="receipt-meta">
          <span class="receipt-author">{{ userName(r.submitter_user_id) }}</span>
          <span class="muted small">{{ fmt(r.created_at) }}</span>
        </div>
        <div class="receipt-body">{{ r.content }}</div>
      </div>
    </el-dialog>
  </div>
</template>

<script setup>
import { t } from '../i18n'
import { ref, reactive, computed, onMounted } from 'vue'
import { ElMessageBox } from 'element-plus'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { Search, Plus, Refresh, View, EditPen, CircleCheck, CircleClose, List } from '@element-plus/icons-vue'
import api from '../utils/request'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const canWrite = computed(() => auth.can('/api/v1/tasks', 'POST'))
const canApprove = computed(() => auth.can('/api/v1/tasks/approve', 'POST'))
const canReadUsers = computed(() => auth.can('/api/v1/users', 'GET'))

const loading = ref(false)
const items = ref([])
const q = ref('')
const statusFilter = ref('')
const nextCursor = ref('')
const pageCursors = ref([''])  // 每页起始游标，首页为空串
const users = ref([])
const userMap = ref({})

const createVisible = ref(false)
const creating = ref(false)
const receiptVisible = ref(false)
const receiptText = ref('')
const submitting = ref(false)
const currentTask = ref(null)

const detailVisible = ref(false)
const detailTask = ref(null)
const detailReceipts = ref([])

const form = reactive({ title: '', description: '', assignee_user_id: '', due_at: null })

const hasPrev = computed(() => pageCursors.value.length > 1)
const hasNext = computed(() => !!nextCursor.value)

/** 按 UTF-8 字节校验长度，与后端字节上限一致。 */
function byteLength(s) { return new TextEncoder().encode(s || '').length }

function userName(id) { return userMap.value[id] || '—' }
function fmt(v) { return formatDateTime(v) }
function statusLabel(s) { return { pending: t('待处理'), submitted: t('待验收'), accepted: t('已完成'), rejected: t('已驳回'), canceled: t('已取消') }[s] || s }
function statusColor(s) { return { pending: 'info', submitted: 'warning', accepted: 'success', rejected: 'danger', canceled: 'info' }[s] || 'info' }
function isTerminal(s) { return s === 'accepted' || s === 'canceled' }
function isOverdue(d) { return d && new Date(d) < new Date() }

function meId() { return auth.user?.user_id || '' }

function canReceipt(row) {
  return canWrite.value && row.assignee_user_id === meId() && (row.status === 'pending' || row.status === 'rejected')
}
function canReview(row) {
  return canApprove.value && row.creator_user_id === meId() && row.status === 'submitted'
}
function canCancel(row) {
  return canWrite.value && row.creator_user_id === meId() && (row.status === 'pending' || row.status === 'submitted')
}

async function load(cursor) {
  loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (q.value) params.q = q.value
    if (statusFilter.value) params.status = statusFilter.value
    const res = await api.get('/api/v1/tasks', { params })
    items.value = res.items || []
    nextCursor.value = res.next_cursor || ''
  } catch {
    items.value = []
    nextCursor.value = ''
  } finally { loading.value = false }
}

/** 条件变化时回到第一页。 */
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

async function loadUsers() {
  if (!canReadUsers.value) return
  try {
    const res = await api.get('/api/v1/users', { params: { limit: 500 } })
    const list = res.items || []
    users.value = list
    const map = {}
    for (const u of list) map[u.id] = u.username
    userMap.value = map
  } catch { users.value = [] }
}

function openCreate() {
  Object.assign(form, { title: '', description: '', assignee_user_id: '', due_at: null })
  createVisible.value = true
  loadUsers()
}

async function create() {
  const title = form.title.trim()
  if (!title) { notify.warning(t('请填写标题')); return }
  if (byteLength(title) > 200) { notify.warning(t('标题过长，不能超过 200 字节')); return }
  if (byteLength(form.description) > 4000) { notify.warning(t('描述过长，不能超过 4000 字节')); return }
  creating.value = true
  try {
    const payload = { title, description: form.description }
    if (form.assignee_user_id) payload.assignee_user_id = form.assignee_user_id
    if (form.due_at) payload.due_at = new Date(form.due_at).toISOString()
    await api.post('/api/v1/tasks', payload)
    notify.success(t('任务已创建'))
    createVisible.value = false
    reload()
  } finally { creating.value = false }
}

async function openDetail(row) {
  detailVisible.value = true
  detailTask.value = row
  detailReceipts.value = []
  loadUsers()
  try {
    const res = await api.get(`/api/v1/tasks/${row.id}`)
    detailTask.value = res.task || row
    detailReceipts.value = res.receipts || []
  } catch {
    detailReceipts.value = []
  }
}

function receipt(row) { currentTask.value = row; receiptText.value = ''; receiptVisible.value = true }

async function submitReceipt() {
  const content = receiptText.value.trim()
  if (!content) { notify.warning(t('请填写回执内容')); return }
  if (byteLength(content) > 4000) { notify.warning(t('回执内容过长，不能超过 4000 字节')); return }
  submitting.value = true
  try {
    await api.post(`/api/v1/tasks/${currentTask.value.id}/receipts`, { content })
    notify.success(t('回执已提交'))
    receiptVisible.value = false
    reload()
  } finally { submitting.value = false }
}

async function accept(row) {
  try {
    await ElMessageBox.confirm(t('验收任务「{p0}」的回执？', { p0: row.title }), t('验收'), { type: 'success' })
    await api.post(`/api/v1/tasks/${row.id}/accept`)
    notify.success(t('已验收'))
    reload()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Tasks', 'accept task failed', { error: String(err) })
  }
}

async function reject(row) {
  try {
    await ElMessageBox.confirm(t('驳回任务「{p0}」的回执？负责人可重新提交。', { p0: row.title }), t('驳回回执'), { type: 'warning' })
    await api.post(`/api/v1/tasks/${row.id}/reject`)
    notify.success(t('已驳回'))
    reload()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Tasks', 'reject task failed', { error: String(err) })
  }
}

async function cancel(row) {
  try {
    await ElMessageBox.confirm(t('取消任务「{p0}」？取消后不可恢复。', { p0: row.title }), t('取消任务'), { type: 'warning' })
    await api.post(`/api/v1/tasks/${row.id}/cancel`)
    notify.success(t('已取消'))
    reload()
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Tasks', 'cancel task failed', { error: String(err) })
  }
}

onMounted(() => { loadUsers(); reload() })
</script>

<script>
export default { components: { Search, Plus, Refresh, View, EditPen, CircleCheck, CircleClose, List } }
</script>

<style scoped>
.page-head { display:flex; justify-content:space-between; align-items:flex-start; margin-bottom:4px }
.head-actions { display:flex; gap:8px }
.filter-row { display:flex; gap:12px; align-items:center }
.pager { display:flex; justify-content:flex-end; gap:8px; margin-top:16px }
.overdue { color:var(--danger); font-weight:500 }
.receipt-head { font-size:13px; font-weight:600; color:var(--fg-primary); margin:16px 0 8px }
.receipt-item { border:1px solid var(--border); border-radius:8px; padding:10px 12px; margin-bottom:8px }
.receipt-meta { display:flex; justify-content:space-between; margin-bottom:6px }
.receipt-author { font-size:13px; font-weight:500; color:var(--fg-primary) }
.receipt-body { font-size:13px; color:var(--fg-secondary); white-space:pre-wrap; word-break:break-word }
</style>
