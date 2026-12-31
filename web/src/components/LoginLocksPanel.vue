<template>
  <div class="login-lock-panel">
    <div class="detail-title">{{ $t('临时登录锁定') }}</div>
    <p class="hint">{{ $t('超级管理员可以查看因登录失败被暂时锁定的账户，并立即解除锁定。') }}</p>
    <p class="hint">
      {{ $t('临时锁定的来源 IP 在「登录与注册」的登录锁定页查看和解除。') }}
      <el-button link type="primary" @click="$router.push('/access?tab=locks')">{{ $t('打开登录锁定') }}</el-button>
    </p>
    <div v-if="loginLockError" class="small">{{ $t('加载失败') }}：{{ loginLockError }}</div>
    <div v-else-if="!loginLocks.length" class="small muted">{{ $t('当前没有临时锁定的账户') }}</div>
    <el-table v-if="!loginLockError && loginLocks.length" :data="loginLocks" stripe size="small" style="margin-top: 8px">
      <el-table-column prop="username" :label="$t('用户名')" min-width="140" />
      <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
      <el-table-column :label="$t('临时登录锁定至')" min-width="180">
        <template #default="{ row }">{{ formatDateTime(row.locked_until) }}</template>
      </el-table-column>
      <el-table-column :label="$t('操作')" width="120">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :loading="unlockingId === row.id" @click="unlockLogin(row)">{{ $t('解除锁定') }}</el-button>
        </template>
      </el-table-column>
    </el-table>
    <div class="detail-title" style="margin-top: 12px">{{ $t('临时锁定的来源 IP') }}</div>
    <div v-if="!loginLockError && !loginLockIPs.length" class="small muted">{{ $t('当前没有临时锁定的来源 IP') }}</div>
    <el-table v-if="!loginLockError && loginLockIPs.length" :data="loginLockIPs" stripe size="small" style="margin-top: 8px">
      <el-table-column prop="ip" :label="$t('来源 IP')" min-width="140" />
      <el-table-column prop="failed_login_attempts" :label="$t('登录失败次数')" width="120" />
      <el-table-column :label="$t('临时登录锁定至')" min-width="180">
        <template #default="{ row }">{{ formatDateTime(row.locked_until) }}</template>
      </el-table-column>
      <el-table-column :label="$t('操作')" width="120">
        <template #default="{ row }">
          <el-button link type="primary" size="small" :loading="unlockingId === row.ip" @click="unlockLoginIP(row)">{{ $t('解除锁定') }}</el-button>
        </template>
      </el-table-column>
    </el-table>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import { formatDateTime } from '../utils/datetime'

const emit = defineEmits(['unlocked'])
const loginLocks = ref([])
const loginLockIPs = ref([])
const loginLockError = ref('')
const unlockingId = ref('')

async function loadLoginLocks() {
  loginLockError.value = ''
  try {
    const res = await api.get('/api/v1/users/login-locks')
    loginLocks.value = res.items || []
    loginLockIPs.value = res.ips || []
  } catch (err) {
    loginLocks.value = []
    loginLockIPs.value = []
    loginLockError.value = err?.classified?.message || err?.message || t('操作失败')
  }
}

async function unlockLogin(row) {
  const ok = await notify.confirm(
    t('确认解除 {p0} 的临时登录锁定？', { p0: row.username }),
    t('操作确认')
  )
  if (!ok) return
  unlockingId.value = row.id
  try {
    await api.post(`/api/v1/users/${row.id}/login-unlock`, {})
    notify.success(t('已解除临时登录锁定'))
    await loadLoginLocks()
    emit('unlocked')
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}

async function unlockLoginIP(row) {
  const ok = await notify.confirm(
    t('确认解除来源 {p0} 的临时登录锁定？', { p0: row.ip }),
    t('操作确认')
  )
  if (!ok) return
  unlockingId.value = row.ip
  try {
    await api.post('/api/v1/users/login-ip-unlock', { ip: row.ip })
    notify.success(t('已解除临时登录锁定'))
    await loadLoginLocks()
  } catch {
    // request.js 已统一提示
  } finally {
    unlockingId.value = ''
  }
}

defineExpose({ load: loadLoginLocks })
</script>

<style scoped>
.login-lock-panel { margin-top: 12px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 6px; }
</style>
