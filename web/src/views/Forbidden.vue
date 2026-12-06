<template>
  <div class="forbidden-page">
    <div class="forbidden-card">
      <div class="forbidden-code">403</div>
      <h1 class="forbidden-title">{{ $t('无权访问') }}</h1>
      <p class="forbidden-lead">{{ $t('你没有访问该页面所需的权限，页面已被拦截，而不是系统故障。') }}</p>

      <div class="forbidden-facts">
        <div class="fact-row">
          <span class="fact-label">{{ $t('访问来源') }}</span>
          <code class="fact-value">{{ fromPath }}</code>
        </div>
        <div class="fact-row">
          <span class="fact-label">{{ $t('所需权限') }}</span>
          <code class="fact-value">{{ requiredPermission }}</code>
        </div>
      </div>

      <p class="forbidden-hint">{{ $t('请联系管理员在「权限策略」中授予以上权限；若权限刚刚变更，请刷新页面重新加载授权信息。') }}</p>

      <div class="forbidden-actions">
        <el-button type="primary" @click="goDashboard">{{ $t('返回控制台') }}</el-button>
        <el-button @click="goBack">{{ $t('返回上一页') }}</el-button>
        <el-button :loading="refreshing" @click="reload">{{ $t('刷新') }}</el-button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const refreshing = ref(false)

const fromPath = computed(() => String(route.query.from || '—'))
const requiredPermission = computed(() => {
  const action = String(route.query.action || '')
  const object = String(route.query.object || '')
  return action && object ? `${action} ${object}` : '—'
})

function goDashboard() { router.push('/dashboard') }
function goBack() {
  if (window.history.length > 1) router.back()
  else router.push('/dashboard')
}

/**
 * 仅 location.reload() 不足以刷新授权信息：本页是顶层 public 路由，
 * 刷新后不会挂载 MainLayout（refreshMe 在那里执行），store 仍读 localStorage 旧权限。
 * 这里显式拉取 /auth/me，再回到来源路径让路由守卫用新权限重新判定。
 */
async function reload() {
  refreshing.value = true
  try {
    await auth.refreshMe()
    const from = String(route.query.from || '/dashboard')
    await router.push(from)
  } finally { refreshing.value = false }
}
</script>

<style scoped>
.forbidden-page {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 24px;
  padding-bottom: calc(24px + env(safe-area-inset-bottom));
  background: var(--bg-page);
}
.forbidden-card {
  width: 100%;
  max-width: 560px;
  padding: 32px;
  border: 1px solid var(--border);
  border-radius: 12px;
  background: var(--bg-panel);
  box-shadow: 0 8px 28px rgba(0, 0, 0, 0.06);
}
.forbidden-code { font-size: 56px; font-weight: 700; line-height: 1; color: var(--warning); font-variant-numeric: tabular-nums; }
.forbidden-title { margin: 12px 0 8px; font-size: 22px; }
.forbidden-lead { margin: 0 0 20px; color: var(--fg-muted); line-height: 1.7; }
.forbidden-facts { border: 1px solid var(--border); border-radius: 8px; overflow: hidden; }
.fact-row { display: flex; gap: 12px; align-items: baseline; padding: 10px 14px; }
.fact-row + .fact-row { border-top: 1px solid var(--border); }
.fact-label { flex: 0 0 88px; color: var(--fg-muted); font-size: 13px; }
.fact-value { font-size: 13px; word-break: break-all; user-select: text; }
.forbidden-hint { margin: 18px 0 22px; color: var(--fg-muted); font-size: 13px; line-height: 1.7; }
.forbidden-actions { display: flex; flex-wrap: wrap; gap: 8px; }
@media (max-width: 420px) {
  .forbidden-card { padding: 22px; }
  .forbidden-code { font-size: 44px; }
  .fact-row { flex-direction: column; gap: 4px; }
  .fact-label { flex: none; }
}
</style>
