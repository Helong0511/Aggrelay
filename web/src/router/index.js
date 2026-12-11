import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { t } from '../i18n'
import { NAV_ITEMS } from '../config/navigation'

// 路由表由导航单一注册表生成：新增页面只需改 config/navigation.js，
// 菜单、路由守卫、面包屑与命令面板会同步生效，避免权限点两处维护漂移。
const VIEW_LOADERS = {
  Dashboard: () => import('../views/Dashboard.vue'),
  Files: () => import('../views/Files.vue'),
  Tasks: () => import('../views/Tasks.vue'),
  Notifications: () => import('../views/Notifications.vue'),
  Users: () => import('../views/Users.vue'),
  AccessSecurity: () => import('../views/AccessSecurity.vue'),
  Roles: () => import('../views/Roles.vue'),
  Permissions: () => import('../views/Permissions.vue'),
  Settings: () => import('../views/Settings.vue'),
  Scheduler: () => import('../views/Scheduler.vue'),
  ResourceSchedule: () => import('../views/ResourceSchedule.vue'),
  TelegramNotify: () => import('../modules/telegram/TelegramNotify.vue'),
  Audit: () => import('../views/Audit.vue'),
  OpenAPI: () => import('../views/OpenAPI.vue'),
  PlatformModules: () => import('../views/platform/Modules.vue')
}

const protectedChildren = NAV_ITEMS.map((item) => ({
  path: item.path.replace(/^\//, ''),
  component: VIEW_LOADERS[item.component],
  meta: { title: item.labelKey, icon: item.icon, permission: item.permission }
}))

const routes = [
  { path: '/login', component: () => import('../views/Login.vue'), meta: { public: true, title: 'login' } },
  { path: '/register', component: () => import('../views/Register.vue'), meta: { public: true, title: 'register' } },
  {
    path: '/',
    component: () => import('../layouts/MainLayout.vue'),
    redirect: '/dashboard',
    children: protectedChildren
  },
  // 无权访问不能静默弹回首页：给出 403、所需权限点与来源路径，便于解释与申请。
  { path: '/403', component: () => import('../views/Forbidden.vue'), meta: { public: true, title: 'forbidden' } },
  // 404 — 已登录用户走独立页面，未登录用户由守卫弹回登录
  { path: '/:pathMatch(.*)*', component: () => import('../views/NotFound.vue'), meta: { public: true, title: 'notFound' } }
]

const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior: () => ({ top: 0 })
})

router.beforeEach((to) => {
  const auth = useAuthStore()
  if (!to.meta.public && !auth.isAuthenticated) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }
  if ((to.path === '/login' || to.path === '/register') && auth.isAuthenticated) {
    return { path: '/dashboard' }
  }
  const need = to.meta.permission
  if (need && auth.isAuthenticated && !auth.can(need.object, need.action)) {
    return { path: '/403', query: { from: to.fullPath, object: need.object, action: need.action } }
  }
})

router.afterEach((to) => {
  if (to.meta?.title) {
    document.title = `${t(to.meta.title)} · Aggrelay`
  }
})

export default router
