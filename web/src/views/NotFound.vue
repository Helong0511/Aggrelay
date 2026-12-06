<template>
  <div class="nf">
    <div class="nf-code mono">404</div>
    <h2 class="nf-title">{{ $t('页面不存在') }}</h2>
    <p class="nf-desc">{{ $t('你访问的地址') }} <span class="mono">{{ route.fullPath }}</span> {{ $t('没有对应页面') }}</p>
    <div class="nf-actions">
      <el-button type="primary" @click="$router.push('/dashboard')">
        <el-icon><HomeFilled /></el-icon>{{ $t('返回控制台') }}
      </el-button>
      <el-button @click="$router.back()">
        <el-icon><Back /></el-icon>{{ $t('返回上一页') }}
      </el-button>
    </div>
  </div>
</template>

<script setup>
import { useRoute } from 'vue-router'
const route = useRoute()
</script>

<style scoped>
.nf {
  min-height: 100vh;
  display: flex; flex-direction: column;
  align-items: center; justify-content: center;
  background: var(--bg-page);
  color: var(--fg-primary);
  padding: 24px;
  text-align: center;
}
.nf-code {
  font-size: 96px; font-weight: 700; line-height: 1;
  color: var(--border-strong);
  letter-spacing: -0.04em;
}
.nf-title { font-size: 22px; margin: 16px 0 8px; }
.nf-desc { color: var(--fg-muted); font-size: 13px; margin: 0 0 28px; }
.nf-desc .mono { color: var(--fg-secondary); }
.nf-actions { display: flex; gap: 12px; }
</style>
