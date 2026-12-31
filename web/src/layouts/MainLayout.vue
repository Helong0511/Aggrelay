<template>
  <el-container class="layout">
    <!-- 桌面端侧栏 -->
    <el-aside v-if="!isMobile" width="224px" class="sidebar">
      <div class="logo">
        <div class="logo-mark">A</div>
        <div class="logo-text">
          <div class="logo-title">Aggrelay</div>
          <div class="logo-sub">{{ t('logoSub') }}</div>
        </div>
      </div>
      <el-menu :default-active="activeMenu" router class="side-menu">
        <el-menu-item-group v-for="group in menuGroups" :key="group.key">
          <template #title>{{ t(group.key) }}</template>
          <el-menu-item v-for="m in group.items" :key="m.path" :index="m.path">
            <el-icon><component :is="m.icon" /></el-icon><span>{{ t(m.labelKey) }}</span>
          </el-menu-item>
        </el-menu-item-group>
      </el-menu>
      <div class="sidebar-footer">
        <span class="env-dot" :class="{ warn: isTest }"></span>{{ envText }}
      </div>
    </el-aside>

    <!-- 移动端抽屉侧栏 -->
    <el-drawer
      v-model="drawerOpen"
      direction="ltr"
      size="264px"
      :with-header="false"
      append-to-body
      class="side-drawer"
    >
      <div class="drawer-body">
        <div class="logo">
          <div class="logo-mark">A</div>
          <div class="logo-text">
            <div class="logo-title">Aggrelay</div>
            <div class="logo-sub">{{ t('logoSub') }}</div>
          </div>
        </div>
        <el-menu :default-active="activeMenu" router class="side-menu" @select="drawerOpen = false">
          <el-menu-item-group v-for="group in menuGroups" :key="group.key">
            <template #title>{{ t(group.key) }}</template>
            <el-menu-item v-for="m in group.items" :key="m.path" :index="m.path">
              <el-icon><component :is="m.icon" /></el-icon><span>{{ t(m.labelKey) }}</span>
            </el-menu-item>
          </el-menu-item-group>
        </el-menu>
        <div class="drawer-footer">
          <div class="tz-row">
            <el-icon class="tz-icon"><Clock /></el-icon>
            <el-select
              v-model="currentTimezone"
              size="small"
              style="width: 100%"
              @change="onTimezoneChange"
            >
              <el-option v-for="tz in TIMEZONES" :key="tz.value" :label="tz.label()" :value="tz.value" />
            </el-select>
          </div>
          <div class="sidebar-footer">
            <span class="env-dot" :class="{ warn: isTest }"></span>{{ envText }}
          </div>
        </div>
      </div>
    </el-drawer>

    <el-container>
      <el-header class="topbar" height="56px">
        <div class="topbar-left">
          <button
            v-if="isMobile"
            class="hamburger"
            type="button"
            :aria-label="t('openMenu')"
            @click="drawerOpen = true"
          >
            <el-icon :size="22"><Menu /></el-icon>
          </button>
          <span v-if="isMobile" class="flat-title">{{ currentTitle || t('consoleTitle') }}</span>
          <el-breadcrumb v-else separator="/" class="crumb">
            <el-breadcrumb-item :to="{ path: '/dashboard' }">{{ t('home') }}</el-breadcrumb-item>
            <el-breadcrumb-item v-if="currentGroupKey">{{ t(currentGroupKey) }}</el-breadcrumb-item>
            <el-breadcrumb-item v-if="route.path !== '/dashboard'">{{ currentTitle }}</el-breadcrumb-item>
          </el-breadcrumb>
        </div>

        <div class="topbar-right">
          <button class="palette-trigger" type="button" :aria-label="t('commandPalette')" @click="paletteOpen = true">
            <el-icon><Search /></el-icon>
            <span v-if="!isMobile">{{ t('commandPalette') }}</span>
            <kbd v-if="!isMobile">Ctrl K</kbd>
          </button>
          <span v-if="isTest" class="env-tag">{{ t('testEnv') }}</span>

          <!-- 语言切换入口对桌面与移动端同时可见；新增语言经 registerMessages 后自动出现。 -->
          <el-dropdown trigger="click" @command="setLanguage" class="lang-picker">
            <button class="lang-btn" type="button" :aria-label="t('languageLabel')">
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

          <div v-if="!isMobile" class="tz-picker">
            <el-icon class="tz-icon"><Clock /></el-icon>
            <el-select
              v-model="currentTimezone"
              size="small"
              style="width: 180px"
              @change="onTimezoneChange"
            >
              <el-option v-for="tz in TIMEZONES" :key="tz.value" :label="tz.label()" :value="tz.value" />
            </el-select>
          </div>

          <el-dropdown trigger="click">
            <div class="user-chip">
              <div class="avatar">{{ initial }}</div>
              <span v-if="!isMobile" class="user-name">{{ auth.username || t('notLoggedIn') }}</span>
              <el-icon><ArrowDown /></el-icon>
            </div>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item @click="showMeInfo">
                  <el-icon><User /></el-icon>{{ t('myAccount') }}
                </el-dropdown-item>
                <el-dropdown-item divided @click="handleLogout">
                  <el-icon><SwitchButton /></el-icon>{{ t('logout') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </el-header>

      <el-main class="content" ref="contentRef">
        <router-view v-slot="{ Component }">
          <keep-alive :include="cachedViews" :max="10">
            <component :is="Component" />
          </keep-alive>
        </router-view>
      </el-main>
    </el-container>
    <CommandPalette v-model="paletteOpen" />
  </el-container>
</template>

<script setup>
import { computed, ref, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import { ArrowDown, SwitchButton, Clock, Menu, Search } from '@element-plus/icons-vue'
import notify from '../utils/notify'
import logger from '../utils/logger'
import { useAuthStore } from '../stores/auth'
import { isTestEnvironment } from '../utils/env'
import { navigationGroups, findNavItem, isNavVisible } from '../config/navigation'
import CommandPalette from '../components/CommandPalette.vue'
import { TIMEZONES, timezone, setTimezone, formatDateTime } from '../utils/datetime'
import { t, setLanguage, currentLanguage, languageOptions } from '../i18n'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

const isTest = isTestEnvironment()
// envText 必须随语言切换重新求值，因此使用 computed 而非一次性常量。
const envText = computed(() => (isTest ? t('testEnv') : t('prodEnv')))

const activeMenu = computed(() => route.meta?.activeMenu || route.path)
// meta.title 是语义键，显示前经 t() 解析，切换语言后面包屑与标题即时更新。
const currentTitle = computed(() => (route.meta?.title ? t(route.meta.title) : ''))
const initial = computed(() => (auth.username || 'U').slice(0, 1).toUpperCase())
const currentTimezone = ref(timezone.value)
const contentRef = ref(null)
// 仅缓存带筛选/分页的工作区页面，避免用户管理、权限页出现跨页过期数据
const cachedViews = ['Files', 'Tasks', 'Notifications']

// 菜单、路由、守卫、面包屑与命令面板共用 config/navigation.js 单一注册表；
// 此处只按权限过滤并分组，无权项直接隐藏（解释由 /403 页面承担）。
const menuGroups = computed(() => navigationGroups()
  .map((group) => ({ ...group, items: group.items.filter((item) => isNavVisible(item, auth.can)) }))
  .filter((group) => group.items.length > 0))
const currentGroupKey = computed(() => findNavItem(route.path)?.group || '')
const paletteOpen = ref(false)

// 移动端判定：≤768px 时侧栏抽屉化、隐藏面包屑与时区选择（时区移入抽屉）
const mql = typeof window !== 'undefined' && window.matchMedia ? window.matchMedia('(max-width: 768px)') : null
const isMobile = ref(!!(mql && mql.matches))
const drawerOpen = ref(false)
function onMediaChange(e) { isMobile.value = e.matches }
onMounted(() => {
  auth.refreshMe()
  if (mql) mql.addEventListener('change', onMediaChange)
})
onBeforeUnmount(() => {
  if (mql) mql.removeEventListener('change', onMediaChange)
})

// 页面滚动容器是 el-main 而非 window，路由切换后需手动回到顶部
watch(() => route.fullPath, () => {
  nextTick(() => {
    if (contentRef.value?.$el) contentRef.value.$el.scrollTop = 0
  })
})

function onTimezoneChange(tz) {
  setTimezone(tz)
  notify.success(t('tzSwitched'))
}

function showMeInfo() {
  // 纯文本拼接，禁止 dangerouslyUseHTMLString，避免用户名字段日后扩展时引入 XSS。
  const lines = [
    `${t('usernameField')}：${auth.username || '—'}`,
    `${t('tokenExpiry')}：${formatDateTime(auth.user?.expires_at)}`,
    `${t('displayTimezone')}：${currentTimezone.value}`
  ]
  ElMessageBox.alert(lines.join('\n'), t('accountTitle'), {
    confirmButtonText: t('okText')
  })
}

async function handleLogout() {
  try {
    await ElMessageBox.confirm(t('logoutConfirm'), t('logoutTitle'), { type: 'warning' })
    auth.logout()
    notify.success(t('logoutSuccess'))
    router.push('/login')
  } catch (err) {
    if (err === 'cancel' || err === 'close') return
    logger.warn('MainLayout', 'logout failed', { error: String(err) })
  }
}
</script>

<style scoped>
.layout { height: 100vh; }
/* 分组导航标题：可辨识但不抢菜单项视觉焦点，窄屏抽屉同样适用。 */
.side-menu :deep(.el-menu-item-group__title) {
  padding: 10px 20px 4px;
  font-size: 11px;
  color: var(--fg-muted);
  letter-spacing: 0.04em;
}
.palette-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--border-strong);
  border-radius: 6px;
  background: var(--bg-panel);
  color: var(--fg-secondary);
  font-size: 12px;
  cursor: pointer;
}
.palette-trigger:hover { background: var(--bg-hover); }
.palette-trigger:focus-visible { outline: 2px solid var(--primary); outline-offset: 1px; }
.palette-trigger kbd {
  padding: 1px 4px;
  border: 1px solid var(--border);
  border-radius: 4px;
  font-size: 10px;
  color: var(--fg-muted);
}
/* 语言切换按钮：与顶栏控件等高，长语言名允许换行而不挤压相邻元素。 */
.lang-btn {
  border: 1px solid var(--border-strong);
  background: var(--bg-panel);
  color: var(--fg-secondary);
  border-radius: 8px;
  padding: 5px 10px;
  font-size: 12px;
  line-height: 1.4;
  cursor: pointer;
  overflow-wrap: anywhere;
  white-space: normal;
}
.lang-btn:hover { background: var(--bg-hover); }
.lang-btn:focus-visible { outline: 2px solid var(--primary); outline-offset: 2px; }
.topbar-right { gap: 10px; }
/* 译文变长时侧栏与顶栏允许换行，避免菜单文字被截断。 */
.side-menu :deep(.el-menu-item) span { overflow-wrap: anywhere; }
html[dir="rtl"] .lang-btn { direction: rtl; }
@media (max-width: 420px) {
  .lang-btn { padding: 4px 7px; font-size: 11px; }
}
.sidebar {
  background: var(--bg-panel);
  border-right: 1px solid var(--border);
  display: flex;
  flex-direction: column;
}
.logo {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 18px 18px 16px;
  border-bottom: 1px solid var(--border);
}
.logo-mark {
  width: 34px; height: 34px;
  background: var(--primary);
  color: #fff;
  border-radius: 8px;
  display: grid; place-items: center;
  font-size: 16px; font-weight: 700;
  flex-shrink: 0;
}
.logo-title { font-size: 15px; font-weight: 600; color: var(--fg-primary); }
.logo-sub { font-size: 11px; color: var(--fg-muted); }
.side-menu { border-right: none; padding: 8px; flex: 1; overflow-y: auto; }
.side-menu :deep(.el-menu-item) {
  height: 44px;
  border-radius: 8px;
  margin-bottom: 2px;
  color: var(--fg-secondary);
}
.side-menu :deep(.el-menu-item:hover) { background: var(--bg-hover); color: var(--fg-primary); }
.side-menu :deep(.el-menu-item.is-active) {
  background: var(--primary-soft);
  color: var(--primary);
  font-weight: 600;
}
.sidebar-footer {
  display: flex; align-items: center; gap: 8px;
  padding: 14px 20px;
  border-top: 1px solid var(--border);
  font-size: 12px; color: var(--fg-muted);
}
.env-dot { width: 8px; height: 8px; border-radius: 50%; background: var(--success); flex-shrink: 0; }
.env-dot.warn { background: var(--warning); }

/* 移动端抽屉 */
.side-drawer :deep(.el-drawer__body) { padding: 0; height: 100%; }
.drawer-body {
  height: 100%;
  display: flex;
  flex-direction: column;
  background: var(--bg-panel);
}
.drawer-body .side-menu :deep(.el-menu-item) { height: 48px; }
.drawer-footer { border-top: 1px solid var(--border); }
.drawer-footer .tz-row {
  display: flex; align-items: center; gap: 8px;
  padding: 12px 16px 4px;
}
.drawer-footer .sidebar-footer { padding: 12px 16px; }

.topbar {
  background: var(--bg-panel);
  border-bottom: 1px solid var(--border);
  display: flex; align-items: center; justify-content: space-between;
  padding: 0 20px;
}
.topbar-left { display: flex; align-items: center; gap: 8px; min-width: 0; }
.crumb { font-size: 13px; }
.hamburger {
  width: 44px; height: 44px;
  margin-left: -10px;
  border: none; background: transparent;
  border-radius: 8px;
  display: grid; place-items: center;
  color: var(--fg-primary);
  cursor: pointer;
}
.hamburger:hover { background: var(--bg-hover); }
.flat-title { font-size: 16px; font-weight: 600; color: var(--fg-primary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.topbar-right { display: flex; align-items: center; gap: 16px; }
.env-tag {
  background: rgba(217, 119, 6, 0.12);
  color: var(--warning);
  border: 1px solid rgba(217, 119, 6, 0.35);
  font-size: 12px; font-weight: 600;
  padding: 3px 10px;
  border-radius: 6px;
  white-space: nowrap;
  letter-spacing: 1px;
}
.tz-picker { display: flex; align-items: center; gap: 6px; }
.tz-icon { color: var(--fg-muted); font-size: 16px; }
.user-chip {
  display: flex; align-items: center; gap: 8px;
  padding: 7px 10px; border-radius: 8px;
  cursor: pointer; transition: background .15s;
}
.user-chip:hover { background: var(--bg-hover); }
.avatar {
  width: 30px; height: 30px; border-radius: 50%;
  background: var(--primary); color: #fff;
  display: grid; place-items: center;
  font-size: 13px; font-weight: 600;
  flex-shrink: 0;
}
.user-name { font-size: 13px; font-weight: 500; color: var(--fg-primary); }
.content { background: var(--bg-page); padding: 20px; overflow-y: auto; }

/* 移动端顶栏收敛 */
@media (max-width: 768px) {
  .topbar { padding: 0 12px; }
  .topbar-right { gap: 8px; }
  .user-chip { padding: 7px 6px; }
  .env-tag { padding: 3px 8px; }
  .content { padding: 12px; }
}
</style>
