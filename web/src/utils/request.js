/**
 * 统一 HTTP 客户端 — 集成 logger + api-helper + notify
 *
 * 基础设施：
 *   logger        — 分级日志，TRACE/DEBUG/INFO/WARN/ERROR/FATAL
 *   api-helper    — 响应解析 + 错误分类（classifyError, ErrorKind）
 *   notify        — UI 提示（成功/警告/错误/确认/去重）
 *
 * 行为规范：
 *   1. 所有 POST/PUT/DELETE 自动注入 Idempotency-Key
 *   2. 每次请求携带当前语言（Accept-Language + X-Aggrelay-Lang），使后端错误提示与页面一致
 *   3. Token 过期自动检测 → 401 → 登出 → 重定向登录页
 *   4. 404/405 默认静默（页面自己处理空态 / 降级）
 *   5. 401/403/429/5xx 自动 notify
 *   6. 业务错误（后端 { code, message }）自动 notify + 抛出带 code 的 Error
 *
 * 消费端用法：
 *   import api from '@/utils/request'
 *
 *   try {
 *     const res = await api.post('/api/v1/tasks', payload)
 *     notify.success('任务已创建')
 *   } catch (err) {
 *     // request.js 已自动 notify 过，这里可选择静默或补充处理
 *     if (err.kind === 'validation') {
 *       // 把字段错误高亮到表单上
 *     }
 *   }
 */

import axios from 'axios'
import { ElMessage } from 'element-plus'
import router from '../router'
import { useAuthStore } from '../stores/auth'
import logger from './logger'
import { classifyError, parseSuccess, ErrorKind } from './api-helper'
import notify from './notify'
import { currentLanguage, LANGUAGE_HEADER, LANGUAGE_OVERRIDE_HEADER, t } from '../i18n'

const api = axios.create({
  baseURL: '',
  timeout: 30000
})

/** 生成合法的 Idempotency-Key（Aggrelay 要求 8-128 可见 ASCII） */
function genIdempotencyKey() {
  // 优先使用密码学随机 UUID，消除同毫秒并发碰撞；仅在不支持的环境下降级。
  const rand = globalThis.crypto?.randomUUID
    ? globalThis.crypto.randomUUID().replace(/-/g, '')
    : Date.now().toString(16) + Math.random().toString(16).slice(2, 10)
  return 'ik-' + Date.now().toString(16) + '-' + rand
}

/** 读取会话令牌（sessionStorage）；兼容旧版 localStorage 残留时立即清除。 */
function readAuthToken() {
  try {
    const session = sessionStorage.getItem('aggrelay_token')
    if (session) return session
  } catch { /* ignore */ }
  try {
    if (localStorage.getItem('aggrelay_token')) {
      localStorage.removeItem('aggrelay_token')
      localStorage.removeItem('aggrelay_user')
      localStorage.removeItem('aggrelay_tenant')
    }
  } catch { /* ignore */ }
  return ''
}

/** JWT 提前 30s 判过期，避免临界时刻发请求 */
function isTokenExpired() {
  try {
    const raw = readAuthToken()
    if (!raw) return true
    const parts = raw.split('.')
    if (parts.length !== 3) return true
    const pad = '='.repeat((4 - parts[1].length % 4) % 4)
    const payload = JSON.parse(atob(parts[1] + pad))
    return (payload.exp ?? 0) - 30 < Date.now() / 1000
  } catch { return true }
}

/**
 * 请求拦截器 — 注入 Token + Idempotency-Key + 性能计时
 */
api.interceptors.request.use(config => {
  // 1. Token
  const token = readAuthToken()
  if (token) {
    if (isTokenExpired()) {
      logger.warn('auth', 'Token expired, force logout')
      const auth = useAuthStore()
      auth.logout()
      if (router.currentRoute.value.path !== '/login') {
        notify.warning(t('登录已过期，请重新登录'))
        router.push({ path: '/login', query: { redirect: router.currentRoute.value.fullPath } })
      }
      return Promise.reject(new axios.Cancel('Token expired'))
    }
    config.headers.Authorization = 'Bearer ' + token
  }

  // 2. Idempotency-Key（Aggrelay 强制）；调用方已显式传入时不得覆盖
  const method = (config.method || '').toLowerCase()
  if (['post', 'put', 'delete', 'patch'].includes(method)) {
    const existing = config.headers['Idempotency-Key'] || config.headers['idempotency-key']
    if (!existing) {
      config.headers['Idempotency-Key'] = genIdempotencyKey()
    }
  }

  // 3. 语言：与后端 httpx.LanguageMiddleware 的协商契约保持一致。
  //    同时写 Accept-Language 与显式覆盖头，确保显式选择优先于浏览器默认值。
  config.headers[LANGUAGE_HEADER] = currentLanguage.value
  config.headers[LANGUAGE_OVERRIDE_HEADER] = currentLanguage.value

  // 4. 性能计时（debug 级别）
  config._startTime = Date.now()
  logger.debug('http→', `${method.toUpperCase()} ${config.url}`, { params: config.params, bodyKeys: config.data ? Object.keys(config.data) : null })

  return config
})

/**
 * 响应拦截器 — 成功解析 + 错误分类 + 自动 notify
 */
api.interceptors.response.use(
  (res) => {
    const cost = Date.now() - (res.config._startTime || Date.now())
    logger.debug('http←', `${res.status} ${res.config.method?.toUpperCase()} ${res.config.url}`, { cost })

    try {
      const parsed = parseSuccess(res.data)
      logger.trace('http-ok', `${res.config.method?.toUpperCase()} ${res.config.url}`, parsed)
      return parsed
    } catch (bizErr) {
      // 后端返回了非零 code — 当作业务失败抛出
      bizErr.status = res.status
      bizErr.url = res.config.url
      notify.warning(bizErr.message || t('业务处理失败'))
      logger.warn('http-biz', `${res.status} ${res.config.url}`, { code: bizErr.code, msg: bizErr.message })
      return Promise.reject(bizErr)
    }
  },
  (err) => {
    // 取消请求（Token 过期主动 reject）→ 静默
    if (axios.isCancel(err)) {
      logger.debug('http-cancel', err.message)
      return Promise.reject(err)
    }

    const classified = classifyError(err)

    switch (classified.kind) {
      case ErrorKind.UNAUTHENTICATED: {
        const url = String(err.config?.url || '')
        const loginAttempt = url.includes('/api/v1/auth/login') || url.includes('/api/v1/auth/mfa/challenge')
        // 登录接口本身返回 401 时，当前就在登录页，仍要把失败原因提示出来。
        if (loginAttempt) {
          notify.error(classified.message)
          break
        }
        // 401 — 自动登出 + 跳转
        if (router.currentRoute.value.path !== '/login') {
          const auth = useAuthStore()
          auth.logout()
          notify.warning(classified.message)
          router.push({ path: '/login', query: { redirect: router.currentRoute.value.fullPath } })
        }
        break
      }
      case ErrorKind.NOT_FOUND:
      case ErrorKind.METHOD_NOT_ALLOWED:
        // 静默 — 页面自己处理
        break
      default:
        if (!classified.silent) notify.fromError(classified)
    }

    // 把分类结果挂到 err 上，消费端可以根据 err.kind 做精细处理。
    // correlation ID 取自服务端 X-Request-Id / Traceparent，供错误态展示与排障关联。
    err.kind = classified.kind
    err.code = classified.code
    err.classified = classified
    const headers = err.response?.headers || {}
    err.requestId = headers['x-request-id'] || headers['traceparent'] || ''

    return Promise.reject(err)
  }
)

/**
 * 文件下载 — 带鉴权头
 * 浏览器 <a download> 不带 Authorization，必须用 fetch → blob
 */
export async function downloadWithAuth(url, filename) {
  const token = readAuthToken()
  logger.info('download', `${url} → ${filename}`)
  const res = await fetch(url, { headers: { Authorization: 'Bearer ' + token } })
  if (!res.ok) {
    const classified = classifyError({ response: { status: res.status, data: await res.json().catch(() => ({})) } })
    notify.fromError(classified)
    throw new Error(t('下载失败'))
  }
  const blob = await res.blob()
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = filename || 'download'
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(a.href)
}

export default api
