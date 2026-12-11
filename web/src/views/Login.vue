<template>
  <div class="login-page">
    <div v-if="isTest" class="env-banner">{{ t('testEnv') }}</div>

    <!-- 语言下拉由 languageOptions 驱动；registerMessages 注册新语言后自动出现。 -->
    <el-dropdown trigger="click" @command="setLanguage">
      <button class="lang-switch" type="button" :aria-label="t('languageLabel')">
        {{ t('languageName') }}
      </button>
      <template #dropdown>
        <el-dropdown-menu>
          <el-dropdown-item
            v-for="option in languageOptions"
            :key="option.value"
            :command="option.value"
            :disabled="option.value === currentLanguage"
          >{{ option.label }}</el-dropdown-item>
        </el-dropdown-menu>
      </template>
    </el-dropdown>

    <div class="login-card">
      <div class="brand">
        <div class="logo-mark">A</div>
        <div>
          <h1 class="brand-title">{{ t('loginTitle') }}</h1>
          <p class="brand-sub">{{ t('brandSub') }}</p>
        </div>
      </div>

      <el-form v-if="!mfaChallenge" ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="handleSubmit">
        <el-form-item prop="username" :label="t('usernameLabel')">
          <el-input v-model="form.username" size="large" :placeholder="t('usernamePlaceholder')" autocomplete="username" @keyup.enter="handleSubmit">
            <template #prefix><el-icon><User /></el-icon></template>
          </el-input>
        </el-form-item>

        <el-form-item prop="password" :label="t('passwordLabel')">
          <el-input
            v-model="form.password"
            type="password"
            size="large"
            :placeholder="t('passwordPlaceholder')"
            show-password
            autocomplete="current-password"
            @keyup.enter="handleSubmit"
          >
            <template #prefix><el-icon><Lock /></el-icon></template>
          </el-input>
        </el-form-item>

        <el-button type="primary" size="large" class="submit-btn" :loading="loading" @click="handleSubmit">
          {{ loading ? t('submitting') : t('submit') }}
        </el-button>
      </el-form>

      <!-- 开启谷歌验证码时的第二步：只持有短期挑战票据，尚未拿到访问令牌。 -->
      <el-form v-else label-position="top" @submit.prevent="handleSubmit">
        <div class="mfa-head">
          <div class="mfa-title">{{ $t('需要二次验证') }}</div>
          <p class="mfa-hint">{{ $t('该账号已开启谷歌验证码，请输入验证器中的动态码完成登录。') }}</p>
        </div>
        <el-form-item :label="$t('验证码')">
          <el-input
            v-model="mfaCode"
            size="large"
            maxlength="6"
            inputmode="numeric"
            autocomplete="one-time-code"
            :placeholder="$t('6 位数字')"
            @keyup.enter="handleSubmit"
          />
        </el-form-item>
        <el-form-item :label="$t('恢复码')">
          <el-input v-model="mfaRecovery" size="large" :placeholder="$t('使用恢复码登录')" @keyup.enter="handleSubmit" />
        </el-form-item>
        <p class="hint">{{ $t('请在 {p0} 分钟内完成验证，票据仅可使用一次。', { p0: Math.ceil((mfaChallenge.expires_in || 300) / 60) }) }}</p>
        <el-button type="primary" size="large" class="submit-btn" :loading="loading" @click="handleSubmit">
          {{ loading ? t('submitting') : $t('验证并登录') }}
        </el-button>
        <el-button text class="mfa-back" @click="backToPassword">{{ $t('返回上一步') }}</el-button>
      </el-form>

      <div class="login-links">
        <span class="muted">{{ t('noAccount') }}</span>
        <el-link type="primary" underline="never" @click="$router.push('/register')">{{ t('registerLink') }}</el-link>
      </div>

      <div class="login-tip">{{ t('loginTip') }}</div>
    </div>

    <div class="login-footer">© {{ new Date().getFullYear() }} Aggrelay</div>
  </div>
</template>

<script setup>
import { ref, reactive, computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { User, Lock } from '@element-plus/icons-vue'
import { useAuthStore } from '../stores/auth'
import { isTestEnvironment } from '../utils/env'
import notify from '../utils/notify'
import {
  t, setLanguage, currentLanguage, languageOptions
} from '../i18n'

const auth = useAuthStore()
const isTest = isTestEnvironment()
const route = useRoute()
const router = useRouter()
const loading = ref(false)
const formRef = ref(null)
const mfaChallenge = ref(null)
const mfaCode = ref('')
const mfaRecovery = ref('')
const form = reactive({ username: '', password: '' })

// rules 必须是响应式的：切换语言后重新校验时提示文案才会跟着变。
const rules = computed(() => ({
  username: [{ required: true, message: t('errRequiredLogin'), trigger: 'blur' }],
  password: [{ required: true, message: t('errRequiredPassword'), trigger: 'blur' }]
}))

function normalizedLogin() {
  return { username: form.username.trim().toLowerCase(), password: form.password }
}

// 清除旧语言下已展开的校验提示，避免界面上同时出现两种语言。
watch(currentLanguage, () => formRef.value?.clearValidate())

function finishLogin() {
  notify.success(t('loginSuccess'))
  const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/dashboard'
  router.replace(redirect)
}

async function handleSubmit() {
  if (mfaChallenge.value) { await submitMFA(); return }
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (!valid) return
    loading.value = true
    try {
      const res = await auth.login(normalizedLogin())
      if (res && res.mfa_required) {
        mfaChallenge.value = res
        mfaCode.value = ''
        mfaRecovery.value = ''
        return
      }
      finishLogin()
    } catch {
      // 失败原因已由页面顶部提示展示，登录框内不再重复显示。
    } finally {
      loading.value = false
    }
  })
}

async function submitMFA() {
  if (!mfaChallenge.value) return
  const code = mfaCode.value.trim()
  const recovery = mfaRecovery.value.trim()
  if (!code && !recovery) { notify.warning(t('验证码或恢复码不能为空')); return }
  loading.value = true
  try {
    await auth.loginWithMFA({
      challenge_token: mfaChallenge.value.challenge_token,
      code, recovery_code: recovery
    })
    mfaChallenge.value = null
    finishLogin()
  } catch {
    // 保留挑战票据与输入便于重试；失败原因只在页面顶部提示。
  } finally { loading.value = false }
}

function backToPassword() {
  mfaChallenge.value = null
  mfaCode.value = ''
  mfaRecovery.value = ''
}
</script>

<style scoped>
.env-banner {
  position: fixed;
  top: 0; left: 0; right: 0;
  background: var(--warning);
  color: #fff;
  text-align: center;
  font-size: 13px;
  font-weight: 600;
  letter-spacing: 2px;
  padding: 7px 12px;
  z-index: 2000;
}
.lang-switch {
  position: fixed;
  top: 14px; right: 14px;
  z-index: 2001;
  border: 1px solid var(--border-strong);
  background: var(--bg-panel);
  color: var(--fg-secondary);
  border-radius: 8px;
  padding: 6px 12px;
  font-size: 12px;
  cursor: pointer;
}
.lang-switch:hover { background: var(--bg-hover); }
.lang-switch:focus-visible { outline: 2px solid var(--primary); outline-offset: 2px; }
.login-page {
  min-height: 100vh;
  background: var(--bg-page);
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 56px 16px 32px;
}
.login-card {
  width: 400px;
  max-width: 100%;
  background: var(--bg-panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 32px;
  box-shadow: 0 4px 24px rgba(16, 24, 40, 0.08);
  /* 英文译文普遍更长，允许在任意字符处换行，避免撑破卡片。 */
  overflow-wrap: anywhere;
}
.brand { display: flex; align-items: center; gap: 12px; margin-bottom: 28px; }
.logo-mark {
  width: 44px; height: 44px;
  background: var(--primary);
  color: #fff;
  border-radius: 10px;
  display: grid; place-items: center;
  font-size: 20px; font-weight: 700;
  flex-shrink: 0;
}
.brand-title { font-size: 18px; font-weight: 600; color: var(--fg-primary); margin: 0; overflow-wrap: anywhere; }
.brand-sub { font-size: 12px; color: var(--fg-muted); margin: 2px 0 0; overflow-wrap: anywhere; }
.submit-btn { width: 100%; height: 42px; margin-top: 4px; font-size: 15px; }
.mfa-head { margin-bottom: 18px; }
.mfa-title { font-size: 16px; font-weight: 600; color: var(--fg-primary); overflow-wrap: anywhere; }
.mfa-hint { font-size: 12px; color: var(--fg-muted); line-height: 1.6; margin: 6px 0 0; overflow-wrap: anywhere; }
.mfa-back { width: 100%; margin-top: 10px; }
.login-links {
  display: flex; align-items: center; justify-content: center; gap: 6px;
  margin-top: 18px; font-size: 13px; flex-wrap: wrap;
}
.login-tip {
  margin-top: 20px; padding-top: 16px; border-top: 1px solid var(--border);
  font-size: 12px; color: var(--fg-muted); line-height: 1.6; overflow-wrap: anywhere;
}
.login-footer { margin-top: 24px; font-size: 12px; color: var(--fg-muted); }

/* 窄屏：卡片内边距收敛，品牌区改为纵向堆叠，避免长译文挤压。 */
@media (max-width: 420px) {
  .login-card { padding: 20px; width: 100%; }
  .brand { flex-direction: column; align-items: flex-start; gap: 8px; }
  .lang-switch { top: 40px; right: 10px; }
}

/* RTL 语言（如阿拉伯语/希伯来语）接入时的布局预留。 */
html[dir="rtl"] .lang-switch { right: auto; left: 14px; }
html[dir="rtl"] .brand { text-align: right; }
html[dir="rtl"] .login-links { flex-direction: row-reverse; }
</style>
