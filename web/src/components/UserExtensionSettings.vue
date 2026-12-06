<template>
  <div class="extension-settings">
    <p class="hint">{{ $t('平台用户、代理、客户、下游都归用户管理；管理员、财务、营运、操作员是平台用户的角色，不是独立账号类型。') }}</p>

    <el-tabs v-model="activeTab">
      <!-- 1. 用户主体类型与扩展属性 -->
      <el-tab-pane :label="$t('用户扩展')" name="extensions">
        <div v-loading="loading">
          <el-form label-position="top" class="settings-form">
            <el-form-item :label="$t('主体类型')">
              <el-select v-model="extForm.subject_type" style="width: 100%">
                <el-option
                  v-for="type in subjectTypes"
                  :key="type.name"
                  :label="$t(type.label)"
                  :value="type.name"
                />
              </el-select>
              <p class="small muted">{{ $t(subjectTypeDescription) }}</p>
            </el-form-item>
            <el-form-item :label="$t('上级用户 ID')">
              <el-input v-model="extForm.parent_user_id" :placeholder="$t('可空，须为同一租户内的用户 UUID')" maxlength="36" />
            </el-form-item>
            <el-form-item :label="$t('外部业务编号')">
              <el-input v-model="extForm.external_ref" :placeholder="$t('外部系统中的业务编号')" maxlength="128" />
            </el-form-item>
            <el-form-item :label="$t('扩展属性（JSON）')">
              <el-input v-model="extForm.profile_text" type="textarea" :rows="4" :placeholder="$t('扩展属性 JSON 示例')" />
            </el-form-item>
            <div class="detail-row"><span>{{ $t('已启用的第三方账号') }}</span><b>{{ extensions?.active_identity_count ?? 0 }}</b></div>
            <div class="detail-row"><span>{{ $t('谷歌验证码') }}</span><b>{{ extensions?.mfa_enabled ? $t('已开启') : $t('未开启') }}</b></div>
            <div class="detail-actions">
              <el-button
                v-permission="{ object: '/api/v1/user-extensions', action: 'PUT' }"
                type="primary" :loading="savingExtensions" @click="saveExtensions"
              >{{ $t('保存扩展设置') }}</el-button>
              <el-button @click="loadAll">{{ $t('刷新') }}</el-button>
            </div>
          </el-form>
        </div>
      </el-tab-pane>

      <!-- 2. 谷歌验证码（生成 / 首次验证 / 验证 / 开关 / 重置） -->
      <el-tab-pane :label="$t('谷歌验证码')" name="mfa">
        <div v-loading="loading">
          <div class="detail-meta">
            <div class="detail-row"><span>{{ $t('是否开启') }}</span><b>{{ mfa?.enabled ? $t('已开启') : $t('未开启') }}</b></div>
            <div class="detail-row"><span>{{ $t('密钥') }}</span><span>{{ mfa?.has_secret ? $t('已绑定') : $t('未绑定') }}</span></div>
            <div class="detail-row"><span>{{ $t('待绑定') }}</span><span>{{ mfa?.has_pending ? $t('是') : $t('否') }}</span></div>
            <div class="detail-row"><span>{{ $t('首次验证时间') }}</span><span>{{ fmt(mfa?.confirmed_at) || '—' }}</span></div>
            <div class="detail-row"><span>{{ $t('最近验证时间') }}</span><span>{{ fmt(mfa?.last_verified_at) || '—' }}</span></div>
            <div class="detail-row"><span>{{ $t('剩余恢复码') }}</span><span>{{ mfa?.recovery_codes_remaining ?? 0 }}</span></div>
            <div class="detail-row"><span>{{ $t('验证失败次数') }}</span><span>{{ mfa?.failed_attempts ?? 0 }}</span></div>
          </div>

          <div class="detail-actions">
            <el-button
              v-permission="{ object: '/api/v1/user-mfa', action: 'POST' }"
              :loading="generating" @click="generateTOTP"
            >{{ $t('生成密钥') }}</el-button>
            <el-button
              v-permission="{ object: '/api/v1/user-mfa', action: 'PUT' }"
              :disabled="!mfa?.has_secret" @click="toggleMFA"
            >{{ mfa?.enabled ? $t('关闭谷歌验证码') : $t('开启谷歌验证码') }}</el-button>
            <el-button
              v-permission="{ object: '/api/v1/user-mfa', action: 'DELETE' }"
              type="danger" :disabled="!mfa?.has_secret" @click="resetMFA"
            >{{ $t('强制重置') }}</el-button>
          </div>

          <!-- 密钥明文只在本次生成响应里展示一次 -->
          <div v-if="provision" class="provision-box">
            <div class="detail-title">{{ $t('请立即保存，密钥不会再次显示') }}</div>
            <div class="detail-row"><span>{{ $t('密钥') }}</span><code class="secret">{{ provision.secret }}</code></div>
            <el-button size="small" @click="copyText(provision.secret)">{{ $t('复制密钥') }}</el-button>
            <el-form-item :label="$t('验证器配置链接')">
              <el-input :model-value="provision.provisioning_uri" readonly />
            </el-form-item>
            <el-button size="small" @click="copyText(provision.provisioning_uri)">{{ $t('复制链接') }}</el-button>
            <p class="small muted">{{ $t('在 Google Authenticator 中手动输入密钥，或点击验证器配置链接；母版未内置二维码图片。') }}</p>
            <div class="detail-title">{{ $t('一次性恢复码') }}</div>
            <div class="recovery-list">
              <code v-for="code in provision.recovery_codes" :key="code">{{ code }}</code>
            </div>
            <el-button size="small" @click="copyText(provision.recovery_codes.join('\n'))">{{ $t('复制恢复码') }}</el-button>
          </div>

          <el-form label-position="top" class="settings-form">
            <div class="form-grid">
              <el-form-item :label="$t('验证码')">
                <el-input v-model="mfaForm.code" maxlength="6" inputmode="numeric" :placeholder="$t('6 位数字')" />
              </el-form-item>
              <el-form-item :label="$t('恢复码')">
                <el-input v-model="mfaForm.recovery_code" :placeholder="$t('可替代验证码')" />
              </el-form-item>
            </div>
            <div class="detail-actions">
              <el-button
                v-permission="{ object: '/api/v1/user-mfa', action: 'POST' }"
                type="primary" :disabled="!mfa?.has_pending" :loading="confirming" @click="confirmTOTP"
              >{{ $t('首次验证并绑定') }}</el-button>
              <el-button
                v-permission="{ object: '/api/v1/user-mfa', action: 'POST' }"
                :disabled="!mfa?.enabled" :loading="verifying" @click="verifyTOTP"
              >{{ $t('验证') }}</el-button>
            </div>
            <p class="small muted">{{ $t('开启或关闭都需要输入有效的验证码或恢复码；强制重置用于设备丢失。') }}</p>
          </el-form>
        </div>
      </el-tab-pane>

      <!-- 3. 其它平台授权登录信息 -->
      <el-tab-pane :label="$t('其它平台授权')" name="external">
        <div v-loading="loading">
          <p class="small muted">{{ $t('登记其它平台的账号标识与公开资料；访问令牌不明文入库，只保存密钥引用。') }}</p>
          <div class="detail-actions">
            <el-button
              v-permission="{ object: '/api/v1/user-external-identities', action: 'POST' }"
              type="primary" @click="openIdentity()"
            >{{ $t('新增绑定') }}</el-button>
            <el-button @click="loadAll">{{ $t('刷新') }}</el-button>
          </div>
          <el-table :data="identities" stripe size="small" style="margin-top: 12px">
            <el-table-column :label="$t('平台')" min-width="110">
              <template #default="{ row }">{{ $t(row.provider_display_name || row.provider) }}</template>
            </el-table-column>
            <el-table-column prop="provider_user_id" :label="$t('平台账号 ID')" min-width="150" show-overflow-tooltip />
            <el-table-column prop="provider_username" :label="$t('平台用户名')" min-width="120" show-overflow-tooltip />
            <el-table-column prop="email" :label="$t('邮箱')" min-width="140" show-overflow-tooltip />
            <el-table-column :label="$t('状态')" width="90">
              <template #default="{ row }">
                <el-tag size="small" :type="row.status === 'active' ? 'success' : 'info'">
                  <template v-if="row.status === 'active'">{{ $t('正常') }}</template>
                  <template v-else>{{ $t('已撤销') }}</template>
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('操作')" width="150" fixed="right">
              <template #default="{ row }">
                <el-button
                  v-permission="{ object: '/api/v1/user-external-identities', action: 'PUT' }"
                  link type="primary" size="small" @click="openIdentity(row)"
                >{{ $t('编辑') }}</el-button>
                <el-button
                  v-permission="{ object: '/api/v1/user-external-identities', action: 'DELETE' }"
                  link type="danger" size="small" @click="revokeIdentity(row)"
                >{{ $t('解绑') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <div v-if="!identities.length" class="state-block">
            <p class="small muted">{{ $t('暂无第三方账号绑定') }}</p>
          </div>
          <div class="detail-title">{{ $t('已登记的平台目录') }}</div>
          <div class="provider-list">
            <el-tag v-for="p in providers" :key="p.name" size="small" effect="plain" class="provider-tag">
              {{ $t(p.display_name || p.name) }} · {{ p.protocol }}
              <span v-if="!p.enabled"> · {{ $t('已停用') }}</span>
            </el-tag>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>

    <el-dialog v-model="identityVisible" :title="identityEditing ? $t('编辑第三方账号') : $t('新增绑定')" width="480px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item :label="$t('平台')">
          <el-select v-model="identityForm.provider" :disabled="!!identityEditing" style="width: 100%">
            <el-option v-for="p in providers" :key="p.name" :label="$t(p.display_name || p.name)" :value="p.name" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('平台账号 ID')">
          <el-input v-model="identityForm.provider_user_id" :disabled="!!identityEditing" maxlength="255" />
        </el-form-item>
        <el-form-item :label="$t('平台用户名')"><el-input v-model="identityForm.provider_username" maxlength="128" /></el-form-item>
        <el-form-item :label="$t('邮箱')"><el-input v-model="identityForm.email" maxlength="254" /></el-form-item>
        <el-form-item :label="$t('显示名')"><el-input v-model="identityForm.display_name" maxlength="128" /></el-form-item>
        <el-form-item :label="$t('头像地址')"><el-input v-model="identityForm.avatar_url" maxlength="512" /></el-form-item>
        <el-form-item :label="$t('授权范围')"><el-input v-model="identityForm.scopes" maxlength="512" /></el-form-item>
        <el-form-item :label="$t('密钥引用')"><el-input v-model="identityForm.credential_ref" maxlength="255" /></el-form-item>
        <el-form-item :label="$t('其它平台资料（JSON）')">
          <el-input v-model="identityForm.profile_text" type="textarea" :rows="3" />
        </el-form-item>
        <el-form-item :label="$t('状态')">
          <el-select v-model="identityForm.status" style="width: 100%">
            <el-option :label="$t('正常')" value="active" />
            <el-option :label="$t('已撤销')" value="revoked" />
          </el-select>
        </el-form-item>
        <p class="small muted">{{ $t('平台与平台账号 ID 创建后不可修改，避免身份替换。') }}</p>
      </el-form>
      <template #footer>
        <el-button @click="identityVisible = false">{{ $t('取消') }}</el-button>
        <el-button type="primary" :loading="savingIdentity" @click="saveIdentity">{{ $t('确定') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { ref, reactive, computed, watch } from 'vue'
import { t } from '../i18n'
import api from '../utils/request'
import notify from '../utils/notify'
import { formatDateTime } from '../utils/datetime'

const props = defineProps({
  userId: { type: String, required: true }
})

const EXTENSIONS_SOURCE = '/api/v1/user-extensions/catalog'
const activeTab = ref('extensions')
const loading = ref(false)
const subjectTypes = ref([])
const providers = ref([])
const extensions = ref(null)
const mfa = ref(null)
const identities = ref([])
const provision = ref(null)

const extForm = reactive({ subject_type: 'platform', parent_user_id: '', external_ref: '', profile_text: '{}' })
const mfaForm = reactive({ code: '', recovery_code: '' })
const savingExtensions = ref(false)
const generating = ref(false)
const confirming = ref(false)
const verifying = ref(false)
const identityVisible = ref(false)
const identityEditing = ref('')
const savingIdentity = ref(false)
const identityForm = reactive({
  provider: '', provider_user_id: '', provider_username: '', email: '',
  display_name: '', avatar_url: '', profile_text: '{}', scopes: '',
  credential_ref: '', status: 'active'
})

const subjectTypeDescription = computed(() => {
  const found = subjectTypes.value.find((item) => item.name === extForm.subject_type)
  return found ? found.description : ''
})

function fmt(value) { return formatDateTime(value) }
function userPath(suffix = '') { return `/api/v1/users/${props.userId}${suffix}` }

function parseProfile(text) {
  if (!text || !text.trim()) return {}
  const value = JSON.parse(text)
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('invalid profile')
  return value
}

async function loadAll() {
  if (!props.userId) return
  loading.value = true
  try {
    const [catalogRes, extRes, mfaRes, identityRes] = await Promise.all([
      api.get(EXTENSIONS_SOURCE),
      api.get(userPath('/extensions')),
      api.get(userPath('/mfa')),
      api.get(userPath('/external-identities'))
    ])
    subjectTypes.value = catalogRes.subject_types || []
    providers.value = catalogRes.providers || []
    extensions.value = extRes
    mfa.value = mfaRes
    identities.value = identityRes.items || []
    Object.assign(extForm, {
      subject_type: extRes.subject_type || 'platform',
      parent_user_id: extRes.parent_user_id || '',
      external_ref: extRes.external_ref || '',
      profile_text: JSON.stringify(extRes.profile || {}, null, 2)
    })
  } catch {
    // request.js 已统一提示；保留上一次数据便于查看
  } finally { loading.value = false }
}

watch(() => props.userId, () => {
  provision.value = null
  mfaForm.code = ''
  mfaForm.recovery_code = ''
  loadAll()
}, { immediate: true })

async function saveExtensions() {
  let profile
  try { profile = parseProfile(extForm.profile_text) } catch {
    notify.warning(t('扩展属性必须是合法 JSON 对象')); return
  }
  savingExtensions.value = true
  try {
    extensions.value = await api.put(userPath('/extensions'), {
      subject_type: extForm.subject_type,
      parent_user_id: extForm.parent_user_id.trim(),
      external_ref: extForm.external_ref.trim(),
      profile
    })
    notify.success(t('扩展设置已保存'))
  } catch {
    // request.js 已统一提示
  } finally { savingExtensions.value = false }
}

async function generateTOTP() {
  generating.value = true
  try {
    provision.value = await api.post(userPath('/mfa/totp'))
    mfa.value = await api.get(userPath('/mfa'))
    notify.success(t('密钥已生成，请完成首次验证'))
  } catch {
    // request.js 已统一提示
  } finally { generating.value = false }
}

function codePayload() {
  return { code: mfaForm.code.trim(), recovery_code: mfaForm.recovery_code.trim() }
}

async function confirmTOTP() {
  confirming.value = true
  try {
    mfa.value = await api.post(userPath('/mfa/totp/confirm'), codePayload())
    mfaForm.code = ''
    mfaForm.recovery_code = ''
    provision.value = null
    notify.success(t('首次验证成功，谷歌验证码已开启'))
  } catch {
    // request.js 已统一提示
  } finally { confirming.value = false }
}

async function verifyTOTP() {
  verifying.value = true
  try {
    mfa.value = await api.post(userPath('/mfa/totp/verify'), codePayload())
    mfaForm.code = ''
    mfaForm.recovery_code = ''
    notify.success(t('验证成功'))
  } catch {
    // request.js 已统一提示
  } finally { verifying.value = false }
}

async function toggleMFA() {
  if (!mfa.value) return
  const target = !mfa.value.enabled
  const payload = { enabled: target, ...codePayload() }
  if (!payload.code && !payload.recovery_code) {
    notify.warning(t('开启或关闭都需要输入有效的验证码或恢复码')); return
  }
  try {
    mfa.value = await api.put(userPath('/mfa'), payload)
    mfaForm.code = ''
    mfaForm.recovery_code = ''
    notify.success(target ? t('已开启谷歌验证码') : t('已关闭谷歌验证码'))
  } catch {
    // request.js 已统一提示
  }
}

async function resetMFA() {
  const confirmed = await notify.confirm(t('确认强制重置该用户的谷歌验证码？重置后需重新生成并绑定。'), t('强制重置'), { type: 'warning' })
  if (!confirmed) return
  try {
    await api.delete(userPath('/mfa'))
    mfa.value = await api.get(userPath('/mfa'))
    provision.value = null
    notify.success(t('谷歌验证码已重置'))
  } catch {
    // request.js 已统一提示
  }
}

function openIdentity(row) {
  identityEditing.value = row?.id || ''
  Object.assign(identityForm, {
    provider: row?.provider || providers.value[0]?.name || '',
    provider_user_id: row?.provider_user_id || '',
    provider_username: row?.provider_username || '',
    email: row?.email || '',
    display_name: row?.display_name || '',
    avatar_url: row?.avatar_url || '',
    profile_text: JSON.stringify(row?.profile || {}, null, 2),
    scopes: row?.scopes || '',
    credential_ref: '',
    status: row?.status || 'active'
  })
  identityVisible.value = true
}

async function saveIdentity() {
  let profile
  try { profile = parseProfile(identityForm.profile_text) } catch {
    notify.warning(t('扩展属性必须是合法 JSON 对象')); return
  }
  const payload = {
    provider: identityForm.provider,
    provider_user_id: identityForm.provider_user_id.trim(),
    provider_username: identityForm.provider_username.trim(),
    email: identityForm.email.trim(),
    display_name: identityForm.display_name.trim(),
    avatar_url: identityForm.avatar_url.trim(),
    profile,
    scopes: identityForm.scopes.trim(),
    credential_ref: identityForm.credential_ref.trim(),
    status: identityForm.status
  }
  savingIdentity.value = true
  try {
    if (identityEditing.value) {
      await api.put(userPath(`/external-identities/${identityEditing.value}`), payload)
    } else {
      await api.post(userPath('/external-identities'), payload)
    }
    identityVisible.value = false
    notify.success(t('第三方账号已保存'))
    await loadAll()
  } catch {
    // request.js 已统一提示
  } finally { savingIdentity.value = false }
}

async function revokeIdentity(row) {
  const confirmed = await notify.confirm(t('确认解绑「{p0}」的 {p1} 账号？', { p0: row.provider_user_id, p1: row.provider }), t('解绑'), { type: 'warning' })
  if (!confirmed) return
  try {
    await api.delete(userPath(`/external-identities/${row.id}`))
    notify.success(t('已解绑'))
    await loadAll()
  } catch {
    // request.js 已统一提示
  }
}

async function copyText(value) {
  try {
    await navigator.clipboard.writeText(value)
    notify.success(t('已复制'))
  } catch { notify.warning(t('操作失败')) }
}
</script>

<style scoped>
.extension-settings { margin-top: 16px; }
.hint { font-size: 12px; color: var(--fg-muted); line-height: 1.6; }
.small { font-size: 12px; }
.muted { color: var(--fg-muted); }
.detail-row { display: flex; justify-content: space-between; gap: 12px; padding: 5px 0; font-size: 13px; }
.detail-meta { margin: 12px 0; }
.detail-title { font-size: 13px; font-weight: 600; margin: 16px 0 8px; color: var(--fg-primary); }
.detail-actions { display: flex; flex-wrap: wrap; gap: 8px; margin: 12px 0; }
.settings-form { margin-top: 8px; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
.provision-box { border: 1px solid var(--border); border-radius: 8px; padding: 12px; margin: 12px 0; }
.secret { word-break: break-all; font-size: 13px; }
.recovery-list { display: grid; grid-template-columns: 1fr 1fr; gap: 4px 12px; margin-bottom: 8px; }
.recovery-list code { font-size: 11px; word-break: break-all; }
.provider-list { display: flex; flex-wrap: wrap; gap: 6px; }
.provider-tag { max-width: 100%; white-space: normal; }
.state-block { padding: 12px 0; text-align: center; }
</style>
