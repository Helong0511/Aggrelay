<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('登录与注册') }}</h2>
        <p class="page-subtitle">{{ $t('处理注册审核，并解除临时锁定的账户和来源 IP。') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="reloadCurrent" :loading="loading"><el-icon><Refresh /></el-icon>{{ $t('刷新') }}</el-button>
      </div>
    </div>

    <el-tabs v-model="activeTab" @tab-change="onTabChange">
      <el-tab-pane v-if="isSuperAdmin" :label="$t('登录锁定')" name="locks">
        <div class="card">
          <p class="hint">{{ $t('连续登录失败达到 5 次后，账户或来源 IP 会暂时锁定 15 分钟。超级管理员可以在这里提前解除。') }}</p>

          <div class="detail-title">{{ $t('临时锁定的账户') }}</div>
          <div v-if="lockError" class="small">{{ $t('加载失败') }}：{{ lockError }}</div>
          <div v-else-if="!loginLocks.length" class="small muted">{{ $t('当前没有临时锁定的账户') }}</div>
          <el-table v-if="!lockError && loginLocks.length" :data="loginLocks" stripe size="small" style="margin-top: 8px">
            <el-table-column prop="username" :label="$t('用户名')" min-width="140" />
            <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
            <el-table-column :label="$t('临时登录锁定至')" min-width="180">
              <template #default="{ row }">{{ fmt(row.locked_until) }}</template>
            </el-table-column>
            <el-table-column :label="$t('剩余时间')" width="120">
              <template #default="{ row }">{{ remain(row.locked_until) }}</template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="120">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :loading="unlockingId === row.id" @click="unlockLogin(row)">{{ $t('解除锁定') }}</el-button>
              </template>
            </el-table-column>
          </el-table>

          <div class="detail-title section-gap">{{ $t('临时锁定的来源 IP') }}</div>
          <p class="hint">{{ $t('不存在的用户名连续登录失败后，会锁定当时的来源 IP。解除后该来源可以立即重新登录。') }}</p>
          <div class="filter-row">
            <el-input v-model="unlockIP" :placeholder="$t('输入要解除的来源 IP')" clearable style="width: 220px" @keyup.enter="unlockTypedIP" />
            <el-button type="primary" :loading="!!unlockingId && unlockingId === unlockIP.trim()" @click="unlockTypedIP">{{ $t('解除该来源锁定') }}</el-button>
          </div>
          <div v-if="!lockError && !loginLockIPs.length" class="small muted">{{ $t('当前没有临时锁定的来源 IP') }}</div>
          <el-table v-if="!lockError && loginLockIPs.length" :data="loginLockIPs" stripe size="small" style="margin-top: 8px">
            <el-table-column prop="ip" :label="$t('来源 IP')" min-width="160" />
            <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
            <el-table-column :label="$t('临时登录锁定至')" min-width="180">
              <template #default="{ row }">{{ fmt(row.locked_until) }}</template>
            </el-table-column>
            <el-table-column :label="$t('剩余时间')" width="120">
              <template #default="{ row }">{{ remain(row.locked_until) }}</template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="120">
              <template #default="{ row }">
                <el-button link type="primary" size="small" :loading="unlockingId === row.ip" @click="unlockLoginIP(row.ip)">{{ $t('解除锁定') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </el-tab-pane>

      <el-tab-pane v-if="canViewRegs" :label="$t('注册审核')" name="registrations">
        <div class="card">
          <div class="filter-row">
            <el-input v-model="regQuery" :placeholder="$t('搜索申请用户名')" clearable style="width: 200px" @clear="reloadRegs" @keyup.enter="reloadRegs" />
            <el-select v-model="regStatus" style="width: 150px" @change="reloadRegs">
              <el-option :label="$t('待审核')" value="pending" />
              <el-option :label="$t('已通过')" value="approved" />
              <el-option :label="$t('已驳回')" value="rejected" />
              <el-option :label="$t('全部')" value="" />
            </el-select>
            <el-button @click="reloadRegs"><el-icon><Search /></el-icon>{{ $t('查询') }}</el-button>
            <span class="small muted filter-count">{{ $t('本页') }} {{ registrations.length }} {{ $t('条') }}</span>
          </div>
          <el-table v-loading="loading" :data="registrations" stripe style="margin-top: 12px">
            <el-table-column prop="username" :label="$t('申请用户名')" min-width="130" />
            <el-table-column prop="email" :label="$t('邮箱')" min-width="160" show-overflow-tooltip />
            <el-table-column prop="submitted_ip" :label="$t('来源 IP')" min-width="130" />
            <el-table-column :label="$t('状态')" width="100">
              <template #default="{ row }">
                <el-tag size="small" :type="regTagType(row.status)" effect="light">{{ regLabel(row.status) }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('提交时间')" width="170">
              <template #default="{ row }">{{ fmt(row.submitted_at) }}</template>
            </el-table-column>
            <el-table-column :label="$t('审批人')" width="110">
              <template #default="{ row }">{{ row.reviewer_name || '—' }}</template>
            </el-table-column>
            <el-table-column prop="review_note" :label="$t('审批备注')" min-width="140" show-overflow-tooltip />
            <el-table-column :label="$t('操作')" width="180" fixed="right">
              <template #default="{ row }">
                <el-button link type="primary" size="small" @click="openDetail(row)">{{ $t('详情') }}</el-button>
                <template v-if="row.status === 'pending' && canApproveReg">
                  <el-button link type="success" size="small" @click="openApprove(row)">{{ $t('通过') }}</el-button>
                  <el-button link type="danger" size="small" @click="openReject(row)">{{ $t('驳回') }}</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>
          <div v-if="!loading && !registrations.length" class="state-block">
            <p>{{ $t('暂无注册申请') }}</p>
          </div>
          <div class="pager" v-if="regHasPrev || regHasNext">
            <el-button :disabled="!regHasPrev || loading" @click="goRegPrev">{{ $t('上一页') }}</el-button>
            <el-button :disabled="!regHasNext || loading" @click="goRegNext">{{ $t('下一页') }}</el-button>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="approveVisible" :title="$t('通过注册')" width="440px" :close-on-click-modal="false">
      <p>{{ $t('通过「{p0}」的注册申请？通过后该用户即可登录。', { p0: approveUsername }) }}</p>
      <el-form label-position="top">
        <el-form-item :label="$t('通过后分配的角色')">
          <el-select v-model="approveRole" style="width: 100%">
            <el-option v-for="role in approveRoles" :key="role" :label="approveRoleLabel(role)" :value="role" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="approveVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="approving" @click="submitApprove">{{ $t('通过') }}</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="rejectVisible" :title="$t('驳回注册申请')" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('驳回原因')">
          <el-input v-model="rejectNote" type="textarea" :rows="3" maxlength="200" show-word-limit :placeholder="$t('告知申请人被驳回的原因')" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="rejectVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="danger" :loading="rejecting" @click="submitReject">{{ $t('驳回') }}</el-button>
      </template>
    </el-dialog>

    <el-drawer v-model="detailVisible" :title="$t('注册申请详情')" size="420px">
      <div v-if="detailRow" class="detail-meta">
        <div class="detail-row"><span>{{ $t('申请用户名') }}</span><b>{{ detailRow.username }}</b></div>
        <div class="detail-row"><span>{{ $t('邮箱') }}</span><span>{{ detailRow.email || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('来源 IP') }}</span><span>{{ detailRow.submitted_ip || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('浏览器信息') }}</span><span>{{ detailRow.user_agent || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('提交时间') }}</span><span>{{ fmt(detailRow.submitted_at) }}</span></div>
        <div class="detail-row"><span>{{ $t('状态') }}</span><span>{{ regLabel(detailRow.status) }}</span></div>
        <div class="detail-row"><span>{{ $t('审批人') }}</span><span>{{ detailRow.reviewer_name || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('审批时间') }}</span><span>{{ fmt(detailRow.reviewed_at) || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('审批备注') }}</span><span>{{ detailRow.review_note || '—' }}</span></div>
      </div>
    </el-drawer>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Refresh, Search } from '@element-plus/icons-vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import { formatDateTime } from '../utils/datetime'
import { useAuthStore } from '../stores/auth'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const isSuperAdmin = computed(() => (auth.roles || []).includes('admin'))
const canViewRegs = computed(() => auth.can('/api/v1/registrations', 'GET'))
const canApproveReg = computed(() => auth.can('/api/v1/registrations', 'POST'))

const initialTab = route.query.tab === 'registrations' || !isSuperAdmin.value ? 'registrations' : 'locks'
const activeTab = ref(initialTab === 'registrations' && canViewRegs.value ? 'registrations' : (isSuperAdmin.value ? 'locks' : 'registrations'))
const loading = ref(false)
const lockError = ref('')
const loginLocks = ref([])
const loginLockIPs = ref([])
const unlockingId = ref('')
const unlockIP = ref('')

const registrations = ref([])
const regStatus = ref('pending')
const regQuery = ref('')
const regNextCursor = ref('')
const regPageCursors = ref([''])
const regHasPrev = computed(() => regPageCursors.value.length > 1)
const regHasNext = computed(() => !!regNextCursor.value)

const approveVisible = ref(false)
const approving = ref(false)
const approveId = ref('')
const approveUsername = ref('')
const approveRole = ref('customer')
const approveRoles = ['customer', 'agent', 'operator', 'finance', 'operations', 'manager']
function approveRoleLabel(value) {
  return {
    customer: t('客户'), agent: t('代理'), operator: t('操作员'),
    finance: t('财务'), operations: t('营运'), manager: t('管理员')
  }[value] || value
}
const rejectVisible = ref(false)
const rejecting = ref(false)
const rejectId = ref('')
const rejectNote = ref('')
const detailVisible = ref(false)
const detailRow = ref(null)

function fmt(value) { return value ? formatDateTime(value) : '' }
function remain(until) {
  const ms = new Date(until).getTime() - Date.now()
  if (!Number.isFinite(ms) || ms <= 0) return t('即将解除')
  if (ms < 60000) return t('约 {p0} 秒', { p0: Math.ceil(ms / 1000) })
  return t('约 {p0} 分钟', { p0: Math.ceil(ms / 60000) })
}
function regLabel(value) { return { pending: t('待审核'), approved: t('已通过'), rejected: t('已驳回') }[value] || value }
function regTagType(value) { return { pending: 'warning', approved: 'success', rejected: 'danger' }[value] || 'info' }

function syncUrl() {
  const query = { ...route.query }
  if (activeTab.value === 'locks') delete query.tab
  else query.tab = activeTab.value
  router.replace({ query })
}

async function loadLocks() {
  if (!isSuperAdmin.value) return
  lockError.value = ''
  try {
    const res = await api.get('/api/v1/users/login-locks')
    loginLocks.value = res.items || []
    loginLockIPs.value = res.ips || []
  } catch (err) {
    loginLocks.value = []
    loginLockIPs.value = []
    lockError.value = err?.classified?.message || err?.message || t('操作失败')
  }
}

async function unlockLogin(row) {
  const ok = await notify.confirm(t('确认解除 {p0} 的临时登录锁定？', { p0: row.username }), t('操作确认'))
  if (!ok) return
  unlockingId.value = row.id
  try {
    await api.post(`/api/v1/users/${row.id}/login-unlock`, {})
    notify.success(t('已解除临时登录锁定'))
    await loadLocks()
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}

async function unlockLoginIP(ip) {
  const target = String(ip || '').trim()
  if (!target) {
    notify.warning(t('请输入要解除的来源 IP'))
    return
  }
  const ok = await notify.confirm(t('确认解除来源 {p0} 的临时登录锁定？', { p0: target }), t('操作确认'))
  if (!ok) return
  unlockingId.value = target
  try {
    await api.post('/api/v1/users/login-ip-unlock', { ip: target })
    notify.success(t('已解除临时登录锁定'))
    unlockIP.value = ''
    await loadLocks()
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}

function unlockTypedIP() {
  unlockLoginIP(unlockIP.value)
}

async function loadRegs(cursor) {
  if (!canViewRegs.value) return
  loading.value = true
  try {
    const params = { limit: 20 }
    if (cursor) params.cursor = cursor
    if (regStatus.value) params.status = regStatus.value
    if (regQuery.value.trim()) params.q = regQuery.value.trim()
    const res = await api.get('/api/v1/registrations', { params })
    registrations.value = res.items || []
    regNextCursor.value = res.next_cursor || ''
  } catch {
    registrations.value = []
    regNextCursor.value = ''
  } finally {
    loading.value = false
  }
}
function reloadRegs() { regPageCursors.value = ['']; loadRegs('') }
function goRegNext() {
  if (!regNextCursor.value) return
  regPageCursors.value.push(regNextCursor.value)
  loadRegs(regNextCursor.value)
}
function goRegPrev() {
  if (regPageCursors.value.length <= 1) return
  regPageCursors.value.pop()
  loadRegs(regPageCursors.value[regPageCursors.value.length - 1])
}

function openApprove(row) {
  approveId.value = row.id
  approveUsername.value = row.username
  approveRole.value = 'customer'
  approveVisible.value = true
}
async function submitApprove() {
  approving.value = true
  try {
    await api.post(`/api/v1/registrations/${approveId.value}/approve`, { role: approveRole.value })
    notify.success(t('已通过注册申请'))
    approveVisible.value = false
    reloadRegs()
  } catch {
    // request.js 已统一提示
  } finally {
    approving.value = false
  }
}
function openReject(row) {
  rejectId.value = row.id
  rejectNote.value = ''
  rejectVisible.value = true
}
async function submitReject() {
  if (!rejectNote.value.trim()) { notify.warning(t('请填写驳回原因')); return }
  rejecting.value = true
  try {
    await api.post(`/api/v1/registrations/${rejectId.value}/reject`, { note: rejectNote.value.trim() })
    notify.success(t('已驳回注册申请'))
    rejectVisible.value = false
    reloadRegs()
  } catch {
    // request.js 已统一提示
  } finally {
    rejecting.value = false
  }
}
function openDetail(row) {
  detailRow.value = row
  detailVisible.value = true
}

function reloadCurrent() {
  if (activeTab.value === 'locks') loadLocks()
  else reloadRegs()
}
function onTabChange() { syncUrl(); reloadCurrent() }

onMounted(() => {
  loadLocks()
  reloadRegs()
})
</script>

<style scoped>
.page-head { display: flex; justify-content: space-between; align-items: flex-start; margin-bottom: 4px; }
.head-actions { display: flex; gap: 8px; }
.card { padding: 16px; }
.filter-row { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; margin: 8px 0; }
.filter-count { margin-left: auto; }
.hint { margin: 10px 0 2px; color: var(--fg-muted); font-size: 12px; }
.detail-title { font-size: 13px; font-weight: 600; margin-bottom: 10px; }
.section-gap { margin-top: 22px; }
.state-block { padding: 46px 0; text-align: center; color: var(--fg-muted); }
.pager { display: flex; justify-content: flex-end; gap: 8px; margin-top: 16px; }
.detail-meta { display: flex; flex-direction: column; gap: 10px; }
.detail-row { display: flex; justify-content: space-between; gap: 12px; font-size: 13px; }
.detail-row span:first-child { color: var(--fg-muted); flex-shrink: 0; }
.detail-row span:last-child { text-align: right; overflow-wrap: anywhere; }
</style>
