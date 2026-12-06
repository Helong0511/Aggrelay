/**
 * API 响应解析 + 错误码映射 + 业务错误类型
 *
 * 后端 Aggrelay 返回格式（两种）：
 *   1. 成功：直接返回对象或数组（如 auth/login 返回 { token, ... }）
 *   2. 失败：{ code: "xxx", message: "xxx" }
 *
 * 本文件负责：
 *   - 解析 axios response/error 为统一结构 ApiResult<T>
 *   - 映射 HTTP 状态码 + 业务 code → 枚举错误类型 ErrorKind
 *   - 提供 humanMessage() 给 UI 展示
 *   - 区分「可恢复」和「不可恢复」错误，决定是否 silent
 */
import { t } from '../i18n'

import logger from './logger'

/** 统一响应结构（axios 拦截器直接 return res.data，所以这里是后端原始 data） */
export class ApiResult {
  constructor(raw) {
    this.raw = raw
    this.code = raw?.code ?? null        // 业务错误码（后端返回）
    this.message = raw?.message ?? null  // 后端错误描述
    this.data = raw                      // 原始数据（成功时就是 payload）
  }
}

/** 错误类型枚举 — 前端根据类型决定展示策略 */
export const ErrorKind = Object.freeze({
  /** 网络断开 / DNS 解析失败 / 超时 — 可重试 */
  NETWORK: 'network',
  /** CORS 或混合内容 — 配置问题 */
  CORS: 'cors',
  /** 400 参数校验失败 — message 里有具体字段 */
  VALIDATION: 'validation',
  /** 401 Token 过期或无效 — 自动登出 */
  UNAUTHENTICATED: 'unauthenticated',
  /** 403 权限不足 — 禁止访问 */
  FORBIDDEN: 'forbidden',
  /** 404 资源不存在 — 页面空态 */
  NOT_FOUND: 'not_found',
  /** 405 方法不允许 — 页面降级 silent */
  METHOD_NOT_ALLOWED: 'method_not_allowed',
  /** 409 冲突（唯一键重复）— 提示用户 */
  CONFLICT: 'conflict',
  /** 413 上传过大 — 提示大小限制 */
  PAYLOAD_TOO_LARGE: 'payload_too_large',
  /** 422 业务校验失败 — message 里有具体原因 */
  UNPROCESSABLE: 'unprocessable',
  /** 429 限流 — 提示稍后再试 */
  RATE_LIMITED: 'rate_limited',
  /** 5xx 服务端错误 — 可重试 */
  SERVER_ERROR: 'server_error',
  /** 后端返回了未知 code — fallback */
  BUSINESS_ERROR: 'business_error',
  /** 解析失败 / 其他 */
  UNKNOWN: 'unknown'
})

/** 人类可读的默认提示（当后端没返回 message 时用） */
const DEFAULT_MESSAGES = {
  network: () => t('网络连接失败，请检查网络'),
  cors: () => t('跨域请求被拒绝'),
  validation: () => t('请求参数不合法'),
  unauthenticated: () => t('登录已过期，请重新登录'),
  forbidden: () => t('无权访问此资源'),
  not_found: () => t('请求的资源不存在'),
  method_not_allowed: () => t('此操作暂不支持'),
  conflict: () => t('资源已存在或发生冲突'),
  payload_too_large: () => t('上传文件超过服务器限制'),
  unprocessable: () => t('数据校验未通过'),
  rate_limited: () => t('请求过于频繁，请稍后再试'),
  server_error: () => t('服务器暂时不可用，请稍后重试'),
  business_error: () => t('操作失败'),
  unknown: () => t('未知错误')
}

/**
 * 将 axios error 解析为标准化的业务错误对象
 * @param {import('axios').AxiosError} err
 * @returns {{ kind: string, message: string, status: number|null, code: string|null, url: string, retryable: boolean, silent: boolean }}
 */
export function classifyError(err) {
  const status = err.response?.status ?? null
  const body = err.response?.data ?? {}
  const code = body.code ?? null
  const backendMsg = body.message ?? null
  const url = err.config?.url ?? '?'

  let kind = ErrorKind.UNKNOWN
  let message = backendMsg || DEFAULT_MESSAGES.unknown()
  let retryable = false
  let silent = false

  if (err.code === 'ECONNABORTED') {
    kind = ErrorKind.NETWORK
    message = t('请求超时，请检查网络')
    retryable = true
  } else if (!status && (err.message?.includes('Network Error') || err.message?.includes('ERR_CONNECTION'))) {
    kind = ErrorKind.NETWORK
    retryable = true
  } else if (status) {
    switch (status) {
      case 400:
        kind = ErrorKind.VALIDATION
        message = backendMsg || DEFAULT_MESSAGES.validation()
        break
      case 401:
        kind = ErrorKind.UNAUTHENTICATED
        message = backendMsg || DEFAULT_MESSAGES.unauthenticated()
        retryable = false
        break
      case 403:
        kind = ErrorKind.FORBIDDEN
        message = backendMsg || DEFAULT_MESSAGES.forbidden()
        break
      case 404:
        kind = ErrorKind.NOT_FOUND
        message = backendMsg || DEFAULT_MESSAGES.not_found()
        silent = true  // 页面自己处理空态
        break
      case 405:
        kind = ErrorKind.METHOD_NOT_ALLOWED
        message = backendMsg || DEFAULT_MESSAGES.method_not_allowed()
        silent = true  // 后端很多端点不支持 GET，降级 silent
        break
      case 409:
        kind = ErrorKind.CONFLICT
        message = backendMsg || DEFAULT_MESSAGES.conflict()
        break
      case 413:
        kind = ErrorKind.PAYLOAD_TOO_LARGE
        message = backendMsg || DEFAULT_MESSAGES.payload_too_large()
        break
      case 422:
        kind = ErrorKind.UNPROCESSABLE
        message = backendMsg || DEFAULT_MESSAGES.unprocessable()
        break
      case 429:
        kind = ErrorKind.RATE_LIMITED
        message = backendMsg || DEFAULT_MESSAGES.rate_limited()
        retryable = true
        break
      default:
        if (status >= 500 && status < 600) {
          kind = ErrorKind.SERVER_ERROR
          message = backendMsg || DEFAULT_MESSAGES.server_error()
          retryable = true
        } else if (body.code) {
          kind = ErrorKind.BUSINESS_ERROR
          message = backendMsg || DEFAULT_MESSAGES.business_error()
        }
    }
  }

  // 记录日志
  logger.warn('api-error', `[${kind}] ${message}`, { url, status, code, retryable, silent })

  return { kind, message, status, code, url, retryable, silent }
}

/**
 * 解析成功响应（axios 拦截器已 return res.data）
 * Aggrelay 成功时后端直接返回对象，不包 { code: 0, data: ... }
 * 所以 res 就是业务 payload
 */
export function parseSuccess(res) {
  // 如果后端偶尔也返回 { code, data, message } 格式，兼容一下
  if (res && typeof res === 'object' && 'data' in res && 'code' in res) {
    if (res.code === 0 || res.code === null || res.code === undefined) {
      return res.data ?? res
    }
    // 业务 code 非零 — 当作失败
    const err = new Error(res.message || t('业务处理失败'))
    err.kind = ErrorKind.BUSINESS_ERROR
    err.code = res.code
    throw err
  }
  return res
}

/**
 * 从后端错误 message 里提取字段级校验错误
 *  Aggrelay 400 返回格式：{ code: "validation_error", message: "username is required", details: { field: "username" } }
 */
export function extractFieldError(err) {
  const details = err.response?.data?.details
  if (details && typeof details === 'object') return details
  // 从 message 里尝试提取（如 "username is required" → username）
  const m = err.response?.data?.message
  if (m) {
    const field = m.match(/^([a-zA-Z_]+)\b/)?.[1]
    if (field) return { [field]: m }
  }
  return null
}
