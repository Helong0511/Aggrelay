<template>
  <div class="register-page">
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
    <div class="register-card">
      <div class="brand">
        <div class="logo-mark">A</div>
        <div>
          <h1 class="brand-title">{{ $t('申请注册') }}</h1>
          <p class="brand-sub">{{ $t('提交后需管理员或运营人员审核') }}</p>
        </div>
      </div>

      <div v-if="submitted" class="success-panel">
        <el-result icon="success" :title="$t('申请已提交')" :sub-title="$t('管理员审核通过后即可使用该账号登录。')">
          <template #extra>
            <el-button type="primary" @click="$router.replace('/login')">{{ $t('返回登录') }}</el-button>
          </template>
        </el-result>
        <div class="audit-note">
          {{ $t('系统已记录本次注册的提交时间、来源 IP 与浏览器信息，用于安全审计。') }}
        </div>
      </div>

      <template v-else>
        <el-form ref="formRef" :model="form" :rules="rules" label-position="top" @submit.prevent="handleSubmit">
          <el-form-item prop="username" :label="$t('用户名')">
            <el-input v-model="form.username" size="large" :placeholder="$t('3-128 位，小写字母、数字、点、下划线或连字符')" autocomplete="username">
              <template #prefix><el-icon><User /></el-icon></template>
            </el-input>
          </el-form-item>

          <el-form-item prop="email" :label="$t('邮箱（选填）')">
            <el-input v-model="form.email" size="large" :placeholder="$t('用于接收审核结果通知')" autocomplete="email">
              <template #prefix><el-icon><Message /></el-icon></template>
            </el-input>
          </el-form-item>

          <el-form-item prop="password" :label="$t('密码')">
            <el-input v-model="form.password" type="password" size="large" show-password :placeholder="$t('至少 8 位')" autocomplete="new-password">
              <template #prefix><el-icon><Lock /></el-icon></template>
            </el-input>
          </el-form-item>

          <el-form-item prop="confirm" :label="$t('确认密码')">
            <el-input v-model="form.confirm" type="password" size="large" show-password :placeholder="$t('再次输入密码')" autocomplete="new-password" @keyup.enter="handleSubmit">
              <template #prefix><el-icon><Lock /></el-icon></template>
            </el-input>
          </el-form-item>

          <el-button type="primary" size="large" class="submit-btn" :loading="loading" @click="handleSubmit">
            {{ loading ? $t('提交中…') : $t('提交注册申请') }}
          </el-button>
        </el-form>

        <div class="login-links">
          <span class="muted">{{ $t('已有账号？') }}</span>
          <el-link type="primary" underline="never" @click="$router.replace('/login')">{{ $t('返回登录') }}</el-link>
        </div>

        <div class="register-tip">{{ t('registerTip') }}</div>
      </template>
    </div>
  </div>
</template>

<script setup>
import { t, setLanguage, currentLanguage, languageOptions } from '../i18n'
import { ref, reactive } from 'vue'
import { User, Lock, Message } from '@element-plus/icons-vue'
import api from '../utils/request'
import notify from '../utils/notify'

const formRef = ref(null)
const loading = ref(false)
const submitted = ref(false)

const form = reactive({ username: '', email: '', password: '', confirm: '' })

const rules = {
  username: [
    { required: true, message: t('请输入用户名'), trigger: 'blur' },
    { pattern: /^[a-zA-Z0-9._-]{3,128}$/, message: t('仅支持字母、数字、点、下划线或连字符，3-128 位'), trigger: 'blur' }
  ],
  email: [
    { type: 'email', message: t('邮箱格式不正确'), trigger: 'blur' }
  ],
  password: [
    { required: true, message: t('请输入密码'), trigger: 'blur' },
    { min: 8, message: t('密码至少 8 位'), trigger: 'blur' }
  ],
  confirm: [
    { required: true, message: t('请再次输入密码'), trigger: 'blur' },
    {
      validator: (_rule, value, callback) => {
        if (value !== form.password) callback(new Error(t('两次输入的密码不一致')))
        else callback()
      },
      trigger: 'blur'
    }
  ]
}

async function handleSubmit() {
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (!valid) return
    loading.value = true
    try {
      await api.post('/api/v1/auth/register', {
        username: form.username.trim().toLowerCase(),
        email: form.email.trim(),
        password: form.password
      })
      submitted.value = true
      notify.success(t('注册申请已提交，等待审核'))
    } catch {
      // 失败原因已由页面顶部提示展示，注册框内不再重复显示。
    } finally {
      loading.value = false
    }
  })
}
</script>

<style scoped>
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
.register-page {
  min-height: 100vh;
  background: var(--bg-page);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 32px 16px;
}
.register-card {
  width: 440px;
  max-width: 100%;
  background: var(--bg-panel);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 32px;
  box-shadow: 0 4px 24px rgba(16, 24, 40, 0.08);
  overflow-wrap: anywhere;
}
.register-tip {
  margin-top: 20px;
  padding-top: 16px;
  border-top: 1px solid var(--border);
  font-size: 12px;
  color: var(--fg-muted);
  line-height: 1.6;
}
.brand { display: flex; align-items: center; gap: 12px; margin-bottom: 24px; }
.logo-mark {
  width: 44px; height: 44px;
  background: var(--primary);
  color: #fff;
  border-radius: 10px;
  display: grid; place-items: center;
  font-size: 20px; font-weight: 700;
}
.brand-title { font-size: 18px; font-weight: 600; color: var(--fg-primary); margin: 0; }
.brand-sub { font-size: 12px; color: var(--fg-muted); margin: 2px 0 0; }
.submit-btn { width: 100%; height: 42px; margin-top: 4px; font-size: 15px; }
.login-links { display: flex; align-items: center; justify-content: center; gap: 6px; margin-top: 18px; font-size: 13px; }
.audit-note { font-size: 12px; color: var(--fg-muted); text-align: center; line-height: 1.6; }
</style>
