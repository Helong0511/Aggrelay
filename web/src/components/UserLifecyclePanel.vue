<template>
  <div class="lifecycle-panel">
    <div class="lifecycle-head">
      <div>
        <div class="detail-title">{{ $t('账户生命周期') }}</div>
        <p class="small muted">{{ $t('冻结、禁用与注销必须填写原因并确认；已注销账户不能通过解冻恢复。') }}</p>
      </div>
      <el-button
        v-permission="{ object: '/api/v1/user-lifecycle', action: 'GET' }"
        size="small"
        :loading="loading"
        @click="reload"
      >{{ $t('刷新状态') }}</el-button>
    </div>

    <div v-if="loadError" class="small">{{ $t('加载失败') }}：{{ loadError }}</div>
    <template v-else-if="account">
      <div class="detail-grid">
        <div class="detail-row"><span>{{ $t('当前状态') }}</span>
          <el-tag size="small" :type="statusTagType(account.status)" effect="light">{{ statusLabel(account.status) }}</el-tag>
        </div>
        <div class="detail-row"><span>{{ $t('冻结原因') }}</span><span>{{ account.status_reason || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('冻结期限') }}</span><span>{{ fmt(account.status_until) || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('临时登录锁定至') }}</span><span>{{ fmt(account.locked_until) || '—' }}</span></div>
        <div v-if="canUnlockLogin && loginLocked" class="detail-row">
          <span>{{ $t('临时锁定') }}</span>
          <el-button size="small" type="primary" :loading="unlocking" @click="unlockLogin">{{ $t('解除锁定') }}</el-button>
        </div>
        <div class="detail-row"><span>{{ $t('最近变更时间') }}</span><span>{{ fmt(account.status_changed_at) || '—' }}</span></div>
        <div class="detail-row"><span>{{ $t('内部备注') }}</span><span>{{ account.status_remark || '—' }}</span></div>
      </div>

      <div class="action-row">
        <el-button
          v-if="account.status === 'active'"
          v-permission="{ object: '/api/v1/user-lifecycle/freeze', action: 'POST' }"
          size="small"
          type="warning"
          @click="openAction('freeze', $t('冻结账户'))"
        >{{ $t('冻结账户') }}</el-button>
        <el-button
          v-if="account.status === 'frozen'"
          v-permission="{ object: '/api/v1/user-lifecycle/unfreeze', action: 'POST' }"
          size="small"
          @click="openAction('unfreeze', $t('解除冻结'))"
        >{{ $t('解除冻结') }}</el-button>
        <el-button
          v-if="['active', 'frozen', 'locked'].includes(account.status)"
          v-permission="{ object: '/api/v1/user-lifecycle/disable', action: 'POST' }"
          size="small"
          type="danger"
          @click="openAction('disable', $t('禁用账户'))"
        >{{ $t('禁用账户') }}</el-button>
        <el-button
          v-if="['disabled', 'locked'].includes(account.status)"
          v-permission="{ object: '/api/v1/user-lifecycle/restore', action: 'POST' }"
          size="small"
          type="success"
          @click="openAction('restore', $t('恢复账户'))"
        >{{ $t('恢复账户') }}</el-button>
        <el-button
          v-if="account.status === 'active'"
          v-permission="{ object: '/api/v1/user-lifecycle/lock', action: 'POST' }"
          size="small"
          @click="openAction('lock', $t('锁定账户'))"
        >{{ $t('锁定账户') }}</el-button>
        <el-button
          v-if="['active', 'frozen', 'disabled', 'locked'].includes(account.status)"
          v-permission="{ object: '/api/v1/user-lifecycle/close', action: 'POST' }"
          size="small"
          type="danger"
          @click="openAction('close_request', $t('提交注销'))"
        >{{ $t('提交注销') }}</el-button>
        <el-button
          v-if="account.status === 'closing'"
          v-permission="{ object: '/api/v1/user-lifecycle/close', action: 'POST' }"
          size="small"
          @click="openAction('close_cancel', $t('取消注销'))"
        >{{ $t('取消注销') }}</el-button>
        <el-button
          v-if="account.status === 'closing'"
          v-permission="{ object: '/api/v1/user-lifecycle/close-confirm', action: 'POST' }"
          size="small"
          type="danger"
          @click="openAction('close_confirm', $t('确认注销'))"
        >{{ $t('确认注销') }}</el-button>
        <el-button
          v-if="account.status === 'closed'"
          v-permission="{ object: '/api/v1/user-lifecycle/restore-closed', action: 'POST' }"
          size="small"
          type="warning"
          @click="openAction('restore_closed', $t('受控恢复已注销账户'))"
        >{{ $t('受控恢复已注销账户') }}</el-button>
        <el-button
          v-permission="{ object: '/api/v1/user-lifecycle', action: 'GET' }"
          size="small"
          @click="loadLogs"
        >{{ $t('查看状态变更记录') }}</el-button>
      </div>
    </template>

    <div v-if="logsVisible" class="logs-block">
      <div class="detail-title">{{ $t('状态变更记录') }}</div>
      <div v-if="logsError" class="small">{{ $t('加载失败') }}：{{ logsError }}</div>
      <div v-else-if="!logs.length" class="small muted">{{ $t('暂无变更记录') }}</div>
      <div v-else class="activity-list">
        <div v-for="item in logs" :key="item.id" class="activity-row">
          <span class="small muted">{{ fmt(item.created_at) }}</span>
          <span>{{ statusLabel(item.from_status) }} → {{ statusLabel(item.to_status) }}</span>
          <span class="small">{{ item.operation }}</span>
          <span class="small muted">{{ item.operator_username || '—' }}</span>
          <span class="small">{{ item.reason }}</span>
        </div>
      </div>
    </div>

    <el-dialog v-model="dialogVisible" :title="dialogTitle" width="480px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('操作原因')" required>
          <el-input v-model="form.reason" type="textarea" :rows="3" maxlength="500" show-word-limit />
        </el-form-item>
        <el-form-item :label="$t('备注')">
          <el-input v-model="form.remark" type="textarea" :rows="2" maxlength="2000" show-word-limit />
        </el-form-item>
        <el-form-item v-if="action === 'freeze'" :label="$t('冻结期限')">
          <el-date-picker
            v-model="form.until"
            type="datetime"
            value-format="YYYY-MM-DDTHH:mm:ss[Z]"
            :placeholder="$t('可选，留空表示不设期限')"
            style="width: 100%"
          />
        </el-form-item>
        <p class="hint">{{ $t('高风险操作提交后将立即失效该用户现有登录会话。') }}</p>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="submitAction">{{ $t('确认并提交') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import { formatDateTime } from '../utils/datetime'

const props = defineProps({
  userId: { type: String, required: true },
  canUnlockLogin: { type: Boolean, default: false }
})
const emit = defineEmits(['changed', 'unlocked'])
const unlocking = ref(false)
const loginLocked = computed(() => {
  const until = account.value?.locked_until
  return !!until && new Date(until).getTime() > Date.now()
})

const account = ref(null)
const loading = ref(false)
const loadError = ref('')
const logsVisible = ref(false)
const logs = ref([])
const logsError = ref('')
const dialogVisible = ref(false)
const dialogTitle = ref('')
const action = ref('')
const submitting = ref(false)
const form = reactive({ reason: '', remark: '', until: '' })

const endpoints = {
  freeze: '/lifecycle/freeze',
  unfreeze: '/lifecycle/unfreeze',
  disable: '/lifecycle/disable',
  restore: '/lifecycle/restore',
  lock: '/lifecycle/lock',
  close_request: '/lifecycle/close/request',
  close_cancel: '/lifecycle/close/cancel',
  close_confirm: '/lifecycle/close/confirm',
  restore_closed: '/lifecycle/restore-closed'
}

function statusLabel(value) {
  return {
    active: t('正常'), pending: t('待激活'), frozen: t('冻结'),
    disabled: t('停用'), closing: t('注销中'), closed: t('已注销'), locked: t('锁定')
  }[value] || value
}
function statusTagType(value) {
  return {
    active: 'success', pending: 'info', frozen: 'warning',
    disabled: 'danger', closing: 'warning', closed: 'info', locked: 'warning'
  }[value] || 'info'
}
function fmt(value) { return value ? formatDateTime(value) : '' }

async function reload() {
  if (!props.userId) return
  loading.value = true
  loadError.value = ''
  try {
    account.value = await api.get(`/api/v1/users/${props.userId}/lifecycle`)
  } catch (err) {
    account.value = null
    loadError.value = err?.classified?.message || err?.message || t('操作失败')
  } finally {
    loading.value = false
  }
}

async function unlockLogin() {
  const ok = await notify.confirm(t('确认解除该账户的临时登录锁定？'), t('操作确认'))
  if (!ok) return
  unlocking.value = true
  try {
    await api.post(`/api/v1/users/${props.userId}/login-unlock`, {})
    notify.success(t('已解除临时登录锁定'))
    await reload()
    emit('unlocked')
    emit('changed', account.value)
  } catch {
    // request.js 已统一提示
  } finally {
    unlocking.value = false
  }
}

async function loadLogs() {
  logsVisible.value = true
  logsError.value = ''
  try {
    const res = await api.get(`/api/v1/users/${props.userId}/lifecycle/logs`, { params: { limit: 50 } })
    logs.value = res.items || []
  } catch (err) {
    logs.value = []
    logsError.value = err?.classified?.message || err?.message || t('操作失败')
  }
}

function openAction(name, title) {
  action.value = name
  dialogTitle.value = title
  form.reason = ''
  form.remark = ''
  form.until = ''
  dialogVisible.value = true
}

async function submitAction() {
  const reason = form.reason.trim()
  if (reason.length < 4) {
    notify.warning(t('操作原因至少 4 个字符'))
    return
  }
  const ok = await notify.confirm(
    t('确认执行「{p0}」？此操作将立即影响该用户登录能力。', { p0: dialogTitle.value }),
    t('操作确认')
  )
  if (!ok) return
  submitting.value = true
  try {
    const body = { reason, remark: form.remark.trim(), confirm: true }
    if (action.value === 'freeze' && form.until) body.until = form.until
    account.value = await api.post(`/api/v1/users/${props.userId}${endpoints[action.value]}`, body)
    dialogVisible.value = false
    notify.success(t('账户状态已更新'))
    emit('changed', account.value)
    if (logsVisible.value) await loadLogs()
  } catch {
    // request.js 已统一提示
  } finally {
    submitting.value = false
  }
}

watch(() => props.userId, () => {
  logsVisible.value = false
  logs.value = []
  reload()
}, { immediate: true })

defineExpose({ reload, statusLabel })
</script>

<style scoped>
.lifecycle-panel { display: grid; gap: 12px; }
.lifecycle-head { display: flex; justify-content: space-between; gap: 12px; align-items: flex-start; }
.action-row { display: flex; flex-wrap: wrap; gap: 8px; }
.logs-block { margin-top: 8px; }
.activity-list { display: grid; gap: 8px; }
.activity-row { display: grid; grid-template-columns: 150px 140px 110px 100px 1fr; gap: 8px; align-items: center; }
.detail-grid { display: grid; gap: 6px; }
.detail-row { display: grid; grid-template-columns: 140px 1fr; gap: 8px; }
.detail-title { font-weight: 600; margin-bottom: 4px; }
.hint { color: var(--el-text-color-secondary); font-size: 12px; }
.small { font-size: 12px; }
.muted { color: var(--el-text-color-secondary); }
</style>
