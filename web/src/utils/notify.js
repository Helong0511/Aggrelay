/**
 * 规范化的 UI 消息提示
 *
 * 封装 Element Plus 的 ElMessage + ElMessageBox，统一：
 *   - 成功/信息 3 秒自动消失
 *   - 警告 4 秒
 *   - 错误 6 秒（用户大概率需要仔细读）
 *   - 可手动关闭：showClose: true
 *   - 分组去重：同一 type + message 1 秒内只显示 1 条
 *
 * 用法：
 *   import notify from '@/utils/notify'
 *   notify.success('文件上传成功', { duration: 2500 })
 *   notify.error('登录密码错误')       // 自动 6 秒
 *   notify.confirm('确定删除？', '危险操作', { type: 'warning' })
 */
import { t } from '../i18n'

import { ElMessage, ElMessageBox } from 'element-plus'
import logger from './logger'

/** 去重窗口（毫秒） */
const DEDUP_WINDOW = 1000
const _lastShown = new Map()  // key: "type|message" → timestamp

function shouldShow(type, message) {
  const key = `${type}|${message}`
  const now = Date.now()
  const last = _lastShown.get(key) || 0
  if (now - last < DEDUP_WINDOW) return false
  _lastShown.set(key, now)
  return true
}

/** 默认持续时间（毫秒） */
const DEFAULT_DURATIONS = {
  success: 2500,
  info: 3000,
  warning: 4000,
  error: 6000
}

function _message(type, message, opts = {}) {
  if (!message) return null
  if (!shouldShow(type, message)) {
    logger.debug('notify-dedup', `skip ${type}: ${message}`)
    return null
  }

  const duration = opts.duration ?? DEFAULT_DURATIONS[type] ?? 3000
  const config = {
    message,
    type,
    duration,
    showClose: true,
    grouping: true,
    ...opts
  }

  logger.info('notify', `${type.toUpperCase()}: ${message}`)
  return ElMessage(config)
}

const notify = {
  /** 操作成功 */
  success(msg, opts) { return _message('success', msg, opts) },
  /** 中性提示 */
  info(msg, opts)    { return _message('info', msg, opts) },
  /** 警告（可继续操作） */
  warning(msg, opts) { return _message('warning', msg, opts) },
  /** 错误（操作失败） */
  error(msg, opts)   { return _message('error', msg, opts) },

  /**
   * 统一错误提示 — 接受 classifyError() 的返回
   *  根据 kind 决定：弹窗？toast？静默？
   */
  fromError(classified) {
    if (!classified) return
    const { kind, message, silent } = classified

    // 静默类型：页面自己处理
    if (silent) {
      logger.debug('notify-silent', `[${kind}] ${message}`)
      return
    }

    switch (kind) {
      case 'unauthenticated':
        // 401 由 request.js 拦截器处理跳转，这里只提示一次
        notify.warning(message)
        break
      case 'forbidden':
      case 'conflict':
      case 'payload_too_large':
      case 'unprocessable':
        notify.warning(message)
        break
      case 'rate_limited':
        notify.warning(message)
        break
      case 'network':
      case 'server_error':
        notify.error(message)
        break
      case 'validation':
        notify.warning(message)
        break
      case 'business_error':
        notify.error(message)
        break
      default:
        notify.error(message)
    }
  },

  /**
   * 确认对话框（危险操作）
   * @returns {Promise<boolean>} true=用户点确认，false=取消
   */
  async confirm(content, title = t('确认操作'), opts = {}) {
    const type = opts.type || 'warning'
    try {
      await ElMessageBox.confirm(content, title, {
        type,
        confirmButtonText: opts.confirmText || t('确定'),
        cancelButtonText: opts.cancelText || t('取消'),
        confirmButtonClass: type === 'danger' ? 'el-button--danger' : '',
        dangerouslyUseHTMLString: opts.html === true,
        ...opts
      })
      logger.info('notify-confirm', `user confirmed: ${title}`)
      return true
    } catch {
      logger.debug('notify-confirm', `user cancelled: ${title}`)
      return false
    }
  },

  /** 输入对话框（重置密码等） */
  async prompt(content, title = t('请输入'), opts = {}) {
    try {
      const { value } = await ElMessageBox.prompt(content, title, {
        confirmButtonText: t('确定'),
        cancelButtonText: t('取消'),
        inputValidator: opts.validator,
        inputPlaceholder: opts.placeholder || '',
        inputType: opts.inputType || 'text',
        ...opts
      })
      return value
    } catch { return null }
  }
}

export default notify
