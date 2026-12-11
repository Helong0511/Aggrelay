<template>
  <div>
    <div class="page-head">
      <div>
        <h2 class="page-title">{{ $t('Telegram 通知') }}</h2>
        <p class="page-subtitle">{{ $t('独立模块。总开关默认开启，配置保存在数据表中，保存后热更新生效。') }}</p>
      </div>
      <div class="head-actions">
        <el-button @click="load" :loading="loading">{{ $t('刷新') }}</el-button>
        <el-button
          v-permission="{ object: '/api/v1/telegram/test', action: 'POST' }"
          :loading="testing"
          @click="sendTest"
        >{{ $t('发送测试') }}</el-button>
        <el-button
          v-permission="{ object: '/api/v1/telegram/settings', action: 'PUT' }"
          type="primary"
          :loading="saving"
          @click="save"
        >{{ $t('保存') }}</el-button>
      </div>
    </div>

    <div class="card" v-loading="loading">
      <div v-if="loadError" class="state-block">
        <p>{{ $t('加载失败') }}：{{ loadError }}</p>
        <el-button size="small" @click="load">{{ $t('重试') }}</el-button>
      </div>
      <el-form v-else label-width="140px" class="telegram-form">
        <el-form-item :label="$t('总开关')">
          <el-switch v-model="form.enabled" :active-text="$t('开启')" :inactive-text="$t('关闭')" />
        </el-form-item>
        <el-form-item :label="$t('机器人令牌')">
          <el-input
            v-model="form.bot_token"
            type="password"
            show-password
            :placeholder="form.token_set ? form.token_mask : $t('填写 Bot Token')"
            autocomplete="new-password"
          />
        </el-form-item>
        <el-form-item :label="$t('会话 ID')">
          <el-input v-model="form.chat_id" :placeholder="$t('数字会话 ID 或 @频道名')" />
        </el-form-item>
        <el-form-item :label="$t('接口地址')">
          <el-input v-model="form.api_base" />
        </el-form-item>
        <el-form-item :label="$t('消息格式')">
          <el-select v-model="form.parse_mode" style="width: 220px">
            <el-option :label="$t('纯文本')" value="" />
            <el-option label="HTML" value="HTML" />
            <el-option label="Markdown" value="Markdown" />
            <el-option label="MarkdownV2" value="MarkdownV2" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('话题 ID')">
          <el-input v-model="form.message_thread_id" :placeholder="$t('可选，论坛话题编号')" />
        </el-form-item>
        <el-form-item :label="$t('通知范围')">
          <div class="switch-grid">
            <el-switch v-model="form.notify_login" :active-text="$t('登录')" />
            <el-switch v-model="form.notify_user" :active-text="$t('用户')" />
            <el-switch v-model="form.notify_authz" :active-text="$t('授权')" />
            <el-switch v-model="form.notify_lifecycle" :active-text="$t('账户状态')" />
            <el-switch v-model="form.notify_task" :active-text="$t('任务')" />
            <el-switch v-model="form.notify_file" :active-text="$t('文件')" />
            <el-switch v-model="form.notify_security" :active-text="$t('安全')" />
            <el-switch v-model="form.notify_other" :active-text="$t('其他操作')" />
            <el-switch v-model="form.include_success" :active-text="$t('成功操作')" />
            <el-switch v-model="form.include_failure" :active-text="$t('失败操作')" />
          </div>
        </el-form-item>
        <el-form-item :label="$t('配置版本')">
          <span>{{ form.revision || '-' }}</span>
        </el-form-item>
      </el-form>
    </div>

    <div class="card" style="margin-top: 16px">
      <h3 class="page-title">{{ $t('操作通知规则') }}</h3>
      <el-table :data="rules" stripe>
        <el-table-column prop="label" :label="$t('操作')" min-width="160" />
        <el-table-column prop="event_key" :label="$t('动作')" min-width="200" />
        <el-table-column :label="$t('通知')" width="120">
          <template #default="{ row }">
            <el-switch v-model="row.enabled" />
          </template>
        </el-table-column>
      </el-table>
      <div style="margin-top: 12px">
        <el-button
          v-permission="{ object: '/api/v1/telegram/settings', action: 'PUT' }"
          type="primary"
          :loading="savingRules"
          @click="saveRules"
        >{{ $t('保存规则') }}</el-button>
      </div>
    </div>

    <div class="card" style="margin-top: 16px">
      <h3 class="page-title">{{ $t('最近投递') }}</h3>
      <el-table :data="logs" stripe>
        <el-table-column prop="created_at" :label="$t('时间')" min-width="180" />
        <el-table-column prop="event_key" :label="$t('动作')" min-width="180" />
        <el-table-column prop="status" :label="$t('状态')" width="100" />
        <el-table-column prop="detail" :label="$t('说明')" min-width="220" show-overflow-tooltip />
      </el-table>
    </div>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import api from '../../utils/request'
import { t } from '../../i18n'

const loading = ref(false)
const saving = ref(false)
const savingRules = ref(false)
const testing = ref(false)
const loadError = ref('')
const rules = ref([])
const logs = ref([])
const form = reactive({
  enabled: true,
  bot_token: '',
  token_set: false,
  token_mask: '',
  chat_id: '',
  api_base: 'https://api.telegram.org',
  parse_mode: '',
  message_thread_id: '',
  notify_login: true,
  notify_user: true,
  notify_authz: true,
  notify_lifecycle: true,
  notify_task: true,
  notify_file: true,
  notify_security: true,
  notify_other: true,
  include_success: true,
  include_failure: true,
  revision: 0
})

function applySettings(data) {
  Object.assign(form, {
    enabled: data.enabled !== false,
    bot_token: '',
    token_set: !!data.token_set,
    token_mask: data.token_mask || '',
    chat_id: data.chat_id || '',
    api_base: data.api_base || 'https://api.telegram.org',
    parse_mode: data.parse_mode || '',
    message_thread_id: data.message_thread_id || '',
    notify_login: data.notify_login !== false,
    notify_user: data.notify_user !== false,
    notify_authz: data.notify_authz !== false,
    notify_lifecycle: data.notify_lifecycle !== false,
    notify_task: data.notify_task !== false,
    notify_file: data.notify_file !== false,
    notify_security: data.notify_security !== false,
    notify_other: data.notify_other !== false,
    include_success: data.include_success !== false,
    include_failure: data.include_failure !== false,
    revision: data.revision || 0
  })
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const [settings, ruleRes, logRes] = await Promise.all([
      api.get('/api/v1/telegram/settings'),
      api.get('/api/v1/telegram/rules'),
      api.get('/api/v1/telegram/logs')
    ])
    applySettings(settings?.data || settings || {})
    rules.value = Array.isArray(ruleRes?.items) ? ruleRes.items : (ruleRes?.data?.items || [])
    logs.value = Array.isArray(logRes?.items) ? logRes.items : (logRes?.data?.items || [])
  } catch (e) {
    loadError.value = e?.message || t('加载失败')
  } finally {
    loading.value = false
  }
}

async function save() {
  saving.value = true
  try {
    const payload = {
      enabled: form.enabled,
      chat_id: form.chat_id,
      api_base: form.api_base,
      parse_mode: form.parse_mode,
      message_thread_id: form.message_thread_id,
      notify_login: form.notify_login,
      notify_user: form.notify_user,
      notify_authz: form.notify_authz,
      notify_lifecycle: form.notify_lifecycle,
      notify_task: form.notify_task,
      notify_file: form.notify_file,
      notify_security: form.notify_security,
      notify_other: form.notify_other,
      include_success: form.include_success,
      include_failure: form.include_failure
    }
    if (form.bot_token) payload.bot_token = form.bot_token
    const saved = await api.put('/api/v1/telegram/settings', payload)
    applySettings(saved?.data || saved || {})
    ElMessage.success(t('已保存，配置将热更新生效'))
  } catch {
    // 请求层已提示失败原因，避免未处理的拒绝被当成组件错误。
  } finally {
    saving.value = false
  }
}

async function saveRules() {
  savingRules.value = true
  try {
    const res = await api.put('/api/v1/telegram/rules', { items: rules.value })
    rules.value = Array.isArray(res?.items) ? res.items : rules.value
    ElMessage.success(t('规则已保存'))
  } catch {
    // 请求层已提示失败原因，避免未处理的拒绝被当成组件错误。
  } finally {
    savingRules.value = false
  }
}

async function sendTest() {
  testing.value = true
  try {
    await api.post('/api/v1/telegram/test', {})
    ElMessage.success(t('测试消息已发送'))
    await load()
  } catch {
    // 请求层已提示失败原因，避免未处理的拒绝被当成组件错误。
  } finally {
    testing.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.telegram-form { max-width: 760px; }
.switch-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 12px 20px;
}
</style>
