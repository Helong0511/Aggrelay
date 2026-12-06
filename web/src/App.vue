<template>
  <!-- ElConfigProvider 让分页、日期选择、表单校验等组件库文案随语言一起切换。 -->
  <el-config-provider :locale="elementLocale">
    <router-view />
  </el-config-provider>
</template>

<script setup>
import { computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElConfigProvider } from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import en from 'element-plus/es/locale/lang/en'
import { currentLanguage, t } from './i18n'

const route = useRoute()
const elementLocale = computed(() => (currentLanguage.value === 'en' ? en : zhCn))

// 语言切换不会触发路由变更，因此在这里单独维护页面标题，避免标题停留在旧语言。
watch([currentLanguage, () => route.meta?.title], () => {
  const key = route.meta?.title
  document.title = key ? `${t(key)} · Aggrelay` : 'Aggrelay'
}, { immediate: true })
</script>

<style>
html, body, #app { height: 100%; margin: 0; }
</style>
