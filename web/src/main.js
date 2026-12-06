/**
 * 应用入口 — 全局错误处理 + 初始化顺序
 *
 * 1. 注册 Promise 未处理 rejection（隔离浏览器扩展注入噪声）
 * 2. 注册 JS 运行时未捕获异常（隔离浏览器扩展注入噪声）
 * 3. Pinia + Vue Router + Element Plus 安装
 * 4. 注册 Vue 组件级错误处理
 * 5. 挂载
 */

import { createApp } from 'vue'
import ElementPlus from 'element-plus'
import App from './App.vue'
import { createPinia } from 'pinia'
import router from './router'
import './assets/main.css'
import 'element-plus/dist/index.css'

import logger from './utils/logger'
import notify from './utils/notify'
import { isExtensionSource, isExternalRuntimeError } from './utils/runtime-guard'
import { permissionDirective } from './directives/permission'
import { initLanguage, t } from './i18n'

// 语言协商必须在挂载前完成：Element Plus 的 ElConfigProvider 与首屏文案依赖该结果。
// 优先级为 URL ?lang= > localStorage > Cookie > 浏览器语言 > zh-CN，与后端契约一致。
initLanguage()

// ---------- 全局错误处理 ----------

// Promise 未处理 rejection
// 浏览器扩展（密码管理器、广告拦截、用户脚本等）的 MV3 消息通道常在本页抛出
// "A listener indicated an asynchronous response by returning true..."。这类错误不是
// 应用故障，但会被全局监听器当成业务错误上报，污染 ERROR/FATAL 与远程告警。
// 只对「可确证来自扩展运行时」的条目降级为 DEBUG 并阻止默认的 Uncaught 打印；
// 未知来源与未知文案一律按业务错误原样上报，避免掩盖真实缺陷。
window.addEventListener('unhandledrejection', (event) => {
  if (event.reason?.handled) return
  const reason = event.reason || {}
  const message = reason?.message || 'Promise rejection'
  if (isExternalRuntimeError({ message, filename: reason?.filename, stack: reason?.stack })) {
    logger.debug('external-runtime', message, { source: 'browser-extension' })
    event.preventDefault()
    return
  }
  logger.error('unhandled-rejection', message, {
    url: location.href,
    stack: reason?.stack?.slice(0, 500)
  })
})

// JS 运行时错误：脚本来源明确属于扩展注入时才抑制，避免掩盖本应用的错误。
window.addEventListener('error', (event) => {
  if (event.error?.handled) return
  if (isExtensionSource(event.filename, event.error?.stack)) {
    logger.debug('external-runtime', event.message, { source: 'browser-extension', filename: event.filename })
    event.preventDefault()
    return
  }
  logger.fatal('runtime-error', event.message, {
    filename: event.filename,
    lineno: event.lineno,
    colno: event.colno,
    stack: event.error?.stack?.slice(0, 500)
  })
})

// ---------- 创建应用 ----------
const app = createApp(App)

app.use(createPinia())
app.use(router)
// 组件库文案由 App.vue 的 ElConfigProvider 按当前语言动态提供，避免在此写死单一语言。
app.use(ElementPlus)

// Element Plus 图标 — 全量注册（当前体量可接受）
// 导航注册表只存图标名字符串，靠这里的全局注册解析为组件，保持 config/ 零依赖。
import * as ElementPlusIconsVue from '@element-plus/icons-vue'
for (const [key, component] of Object.entries(ElementPlusIconsVue)) {
  app.component(key, component)
}

// 按钮级权限统一入口；各视图不再各写一份 canManage 判断。
app.directive('permission', permissionDirective)

// Vue 组件级错误（渲染/setup 内的 throw）
app.config.errorHandler = (err, instance, info) => {
  logger.error('vue-error', info, {
    message: err.message,
    component: instance?.$options?.name || instance?.$options?.__name || 'anonymous',
    url: location.href,
    stack: err.stack?.slice(0, 500)
  })
  notify.error(t('组件错误: {p0}', { p0: info }))
}

// 全局属性 — 方便模板里用 $notify / $logger / $t
app.config.globalProperties.$notify = notify
app.config.globalProperties.$logger = logger
app.config.globalProperties.$t = t

app.mount('#app')

logger.info('app-start', `Aggrelay Web mounted`, {
  url: location.href,
  ready: performance.now().toFixed(0) + 'ms'
})
