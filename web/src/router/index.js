import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import { t } from '../i18n'

// meta.title 存放稳定的语义键而非硬编码文案；显示时统一经 t() 解析。
// 这样面包屑、页面标题在语言切换后都能立即跟随，且新增语言无需改路由表。
const routes = [
  { path: '/login', component: () => import('../views/Login.vue'), meta: { public: true, title: 'login' } },
  { path: '/register', component: () => import('../views/Register.vue'), meta: { public: true, title: 'register' } },
  {
    path: '/',
    component: () => import('../layouts/MainLayout.vue'),
    redirect: '/dashboard',
    children: [
      { path: 'dashboard', component: () => import('../views/Dashboard.vue'), meta: { title: 'dashboard', icon: 'DataAnalysis' } },
      { path: 'files', component: () => import('../views/Files.vue'), meta: { title: 'files', icon: 'FolderOpened' } },
      { path: 'tasks', component: () => import('../views/Tasks.vue'), meta: { title: 'tasks', icon: 'List' } },
      { path: 'notifications', component: () => import('../views/Notifications.vue'), meta: { title: 'notifications', icon: 'Bell' } },
      { path: 'users', component: () => import('../views/Users.vue'), meta: { title: 'users', icon: 'User', permission: { object: '/api/v1/users', action: 'POST' } } },
      { path: 'permissions', component: () => import('../views/Permissions.vue'), meta: { title: 'permissions', icon: 'Key', permission: { object: '/api/v1/authz/permissions', action: 'GET' } } }
    ]
  },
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
    return { path: '/dashboard' }
  }
})

router.afterEach((to) => {
  if (to.meta?.title) {
    document.title = `${t(to.meta.title)} · Aggrelay`
  }
})

export default router
