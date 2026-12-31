<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('通知中心') }}</h2>
        <p class="page-subtitle">{{ $t('系统事件 · 任务动态 · 读取管理') }}</p>
      </div>
      <div class="head-actions">
        <el-button v-if="unreadCount > 0" @click="markAll" :loading="marking"><el-icon><Check /></el-icon>{{ $t('全部已读') }}</el-button>
        <el-button @click="reload" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <div class="card">
      <div class="filter-row">
        <el-radio-group v-model="readFilter" @change="reload">
          <el-radio-button value="">{{ $t('全部') }}</el-radio-button>
          <el-radio-button value="unread">{{ $t('未读（') }}{{ unreadCount }}）</el-radio-button>
          <el-radio-button value="read">{{ $t('已读') }}</el-radio-button>
        </el-radio-group>
        <span class="small muted" style="margin-left:auto">{{ $t('本页') }} {{ items.length }} {{ $t('条') }}</span>
      </div>

      <div v-loading="loading" style="margin-top:12px">
        <div
          v-for="n in items" :key="n.id"
          class="notif-item" :class="{ unread: !n.read_at }"
          @click="openDetail(n)">
          <div class="notif-dot" v-if="!n.read_at"></div>
          <div class="notif-main">
            <div class="notif-title-row">
              <span class="notif-title">{{ titleOf(n) }}</span>
              <el-tag v-if="n.read_at" size="small" type="info" effect="plain">{{ $t('已读') }}</el-tag>
              <el-tag v-else size="small" type="danger" effect="light">{{ $t('未读') }}</el-tag>
            </div>
            <div class="notif-preview">{{ previewOf(n) }}</div>
            <div class="notif-time">{{ fmt(n.created_at) }}</div>
          </div>
          <el-button
            v-if="!n.read_at" link type="primary" size="small"
            @click.stop="markRead(n)"><el-icon><Check /></el-icon>{{ $t('标为已读') }}</el-button>
        </div>

        <div v-if="!loading && !items.length" style="text-align:center;padding:60px 0;color:var(--fg-muted)">
          <el-icon size="48" style="color:var(--border-strong)"><Bell /></el-icon>
          <p style="margin-top:12px">{{ readFilter === 'unread' ? $t('没有未读通知') : readFilter === 'read' ? $t('暂无已读通知') : $t('暂无通知') }}</p>
        </div>

        <div class="pager" v-if="nextCursor">
          <el-button :loading="loadingMore" @click="loadMore">{{ $t('加载更多') }}</el-button>
        </div>
      </div>
    </div>

    <el-drawer v-model="detailVisible" :title="$t('通知详情')" size="420px">
      <template v-if="detail">
        <div class="detail-block">
          <div class="detail-label">{{ $t('类型') }}</div>
          <div>{{ typeLabel(detail.type) }}</div>
        </div>
        <div class="detail-block">
          <div class="detail-label">{{ $t('时间') }}</div>
          <div>{{ fmt(detail.created_at) }}</div>
        </div>
        <div class="detail-block">
          <div class="detail-label">{{ $t('内容') }}</div>
          <div style="white-space:pre-wrap;word-break:break-word">{{ bodyOf(detail) }}</div>
        </div>
      </template>
    </el-drawer>
  </div>
</template>

<script setup>
import { t } from '../i18n'
import { ref, onMounted } from 'vue'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { Check, Refresh, Bell } from '@element-plus/icons-vue'
import api from '../utils/request'
import { formatDateTime } from '../utils/datetime'

const loading = ref(false)
const loadingMore = ref(false)
const marking = ref(false)
const items = ref([])
const readFilter = ref('')
const nextCursor = ref('')
const unreadCount = ref(0)

const detailVisible = ref(false)
const detail = ref(null)

function fmt(v) { return formatDateTime(v) }

function typeLabel(t) {
  return { task_created: t('任务创建'), task_receipt: t('任务回执'), task_accepted: t('任务验收'),
    task_rejected: t('任务驳回'), task_canceled: t('任务取消'), file_uploaded: t('文件上传'),
    system: t('系统通知') }[t] || t('通知')
}

function titleOf(n) {
  return n.title || typeLabel(n.type)
}

function previewOf(n) {
  return n.body || ''
}

function bodyOf(n) {
  return n.body || t('（无正文）')
}

async function load(cursor, append = false) {
  if (append) loadingMore.value = true; else loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (readFilter.value) params.status = readFilter.value
    const res = await api.get('/api/v1/notifications', { params })
    const list = res.items || []
    items.value = append ? items.value.concat(list) : list
    nextCursor.value = res.next_cursor || ''
    if (!append) unreadCount.value = res.unread_count ?? 0
  } catch {
    if (!append) { items.value = []; nextCursor.value = '' }
  } finally { loading.value = false; loadingMore.value = false }
}

function reload() { load('') }
function loadMore() { load(nextCursor.value, true) }

async function markRead(n) {
  try {
    await api.post(`/api/v1/notifications/${n.id}/read`)
    n.read_at = new Date().toISOString()
    if (unreadCount.value > 0) unreadCount.value -= 1
    notify.success(t('已标记为已读'))
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('Notifications', 'mark notification read failed', { error: String(err) })
  }
}

async function openDetail(n) {
  detail.value = n
  detailVisible.value = true
  if (!n.read_at) await markRead(n)
}

async function markAll() {
  marking.value = true
  try {
    const unread = items.value.filter(n => !n.read_at)
    let failed = 0
    for (const n of unread) {
      try {
        await api.post(`/api/v1/notifications/${n.id}/read`)
      } catch (err) {
        failed += 1
        logger.warn('Notifications', 'batch mark read failed', { id: n.id, error: String(err) })
      }
    }
    unreadCount.value = Math.max(0, unreadCount.value - (unread.length - failed))
    if (failed === 0) {
      notify.success(t('当前页通知已全部标记为已读'))
    } else {
      notify.warning(t('有 {p0} 条通知标记失败，请重试', { p0: failed }))
    }
    reload()
  } finally { marking.value = false }
}

onMounted(reload)
</script>

<script>
export default { components: { Check, Refresh, Bell } }
</script>

<style scoped>
.page-head { display:flex; justify-content:space-between; align-items:flex-start; margin-bottom:4px }
.head-actions { display:flex; gap:8px }
.filter-row { display:flex; gap:12px; align-items:center }
.pager { display:flex; justify-content:center; margin-top:16px }
.notif-item { display:flex; align-items:flex-start; gap:10px; padding:14px 12px; border-bottom:1px solid var(--border); cursor:pointer; border-radius:8px }
.notif-item:hover { background:var(--bg-hover) }
.notif-item.unread { background:rgba(22,119,255,.03) }
.notif-dot { width:8px; height:8px; border-radius:50%; background:var(--primary); margin-top:7px; flex-shrink:0 }
.notif-main { flex:1; min-width:0 }
.notif-title-row { display:flex; align-items:center; gap:8px }
.notif-title { font-size:14px; font-weight:500; color:var(--fg-primary) }
.notif-preview { font-size:13px; color:var(--fg-muted); margin-top:4px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap }
.notif-time { font-size:12px; color:var(--fg-muted); margin-top:4px }
.detail-block { margin-bottom:16px }
.detail-label { font-size:12px; color:var(--fg-muted); margin-bottom:4px }
</style>
