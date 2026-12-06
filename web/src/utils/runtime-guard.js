/**
 * 跨浏览器运行时守卫 —— 隔离浏览器扩展注入噪声 + 提供 bfcache 安全生命周期 API。
 *
 * 背景：Chromium 控制台常见两类「不是应用故障」的条目。
 *   1. [Violation] Permissions policy violation: unload is not allowed in this document.
 *      Chrome 115 起 unload 由 Permissions-Policy 控制，Chrome 146～154（2026 年）
 *      按网页加载比例全量弃用。该条是浏览器诊断信息，不是 JS 异常，不进 window.onerror。
 *   2. Uncaught (in promise) Error: A listener indicated an asynchronous response by
 *      returning true, but the message channel closed before a response was received.
 *      扩展 chrome.runtime.sendMessage 的异步响应未到达（MV3 service worker 提前失活、
 *      页面在响应前导航等）导致，来源常为 injected.js / content_script_bundle.js，
 *      也可能因 promise 落在页面 world 而被 DevTools 标注为 dashboard:1 之类的文档行。
 *
 * 设计边界（重要）：
 *   - 本模块不修补、不屏蔽、也不能修补浏览器扩展自身；扩展报错需由使用者
 *     在无痕模式（禁用扩展）下复核，或由扩展作者升级修复。
 *   - 只把「可确证来自扩展运行时」的错误从业务错误通道分离，避免污染
 *     logger 的 ERROR/FATAL 与后续远程告警；真实业务错误一律原样上报。
 *   - 不调用任何浏览器专有 API（chrome.* / browser.*），因此可在 Node 中直接单测。
 *   - 生命周期 API 只用 pagehide / pageshow / visibilitychange / freeze / resume，
 *     禁止 unload / beforeunload：二者在 bfcache、iOS Safari 与移动端 Chromium 上不可靠。
 */

/** 扩展注入脚本常见的来源协议与文件名；仅用于错误归类，不做任何拦截。 */
const EXTENSION_SCHEMES = [
  'chrome-extension://',
  'moz-extension://',
  'safari-web-extension://',
  'extension://',
  'chrome://',
  'edge-extension://'
]

const INJECTED_FILE = /(?:^|\/)(?:injected\.js|content_script(?:_bundle)?\.js|content\.js|browser-polyfill\.js|webextension-polyfill\.js|page-script\.js|userscript\.js|purplebox\.js)(?::\d+(?::\d+)?)?$/i

/**
 * 扩展运行时独有的错误文案。这些字符串来自浏览器扩展消息通道或权限策略诊断，
 * 业务代码不会自然产生；命中即判定为外部噪声，不进入 ERROR/FATAL。
 */
const EXTERNAL_PATTERNS = [
  /A listener indicated an asynchronous response by returning true/i,
  /The message port closed before a response was received/i,
  /Unchecked runtime\.lastError/i,
  /Could not establish connection\.?\s*Receiving end does not exist/i,
  /Extension context invalidated/i,
  /Permissions policy violation:\s*unload is not allowed/i,
  /\[Violation\][^\n]*\bunload\b/i
]

/** bfcache 安全的页面生命周期事件名，供门禁与调用方共用。 */
export const LIFECYCLE_EVENTS = Object.freeze({
  hide: 'pagehide',
  show: 'pageshow',
  visibility: 'visibilitychange',
  freeze: 'freeze',
  resume: 'resume'
})

/** 判断错误来源文件名是否属于扩展注入脚本或扩展协议。 */
export function isExtensionSource(filename, stack) {
  const parts = [filename, stack].filter((v) => typeof v === 'string' && v.length > 0)
  if (parts.length === 0) return false
  return parts.some((part) => {
    const lower = part.toLowerCase()
    if (EXTENSION_SCHEMES.some((scheme) => lower.includes(scheme))) return true
    const file = lower.split(/[?#]/)[0]
    return INJECTED_FILE.test(file) || /extensions::|chrome-extension|moz-extension/.test(lower)
  })
}

/**
 * 判断一条运行时错误是否可确证为浏览器扩展 / 浏览器策略诊断噪声。
 * 判定为「或」关系：扩展独有文案，或来源命中扩展注入脚本。
 * 未知来源 + 未知文案一律返回 false（按业务错误处理），避免漏报。
 *
 * @param {{message?: string, filename?: string, stack?: string}} error
 * @returns {boolean}
 */
export function isExternalRuntimeError(error) {
  if (!error || typeof error !== 'object') return false
  const message = typeof error.message === 'string' ? error.message : ''
  if (EXTERNAL_PATTERNS.some((pattern) => pattern.test(message))) return true
  return isExtensionSource(error.filename, error.stack)
}

/**
 * 注册页面隐藏回调（pagehide）。event.persisted 为 true 表示进入 bfcache，
 * 此时不得销毁状态或上报「离开」，否则返回键恢复时会重复执行。
 * 返回注销函数；非浏览器环境或非法回调时返回空操作，保证调用方无需判空。
 */
export function onPageHide(handler, target) {
  const win = target || (typeof window !== 'undefined' ? window : null)
  if (!win || typeof win.addEventListener !== 'function' || typeof handler !== 'function') return () => {}
  const listener = (event) => handler({ persisted: Boolean(event && event.persisted), event })
  win.addEventListener(LIFECYCLE_EVENTS.hide, listener)
  return () => win.removeEventListener(LIFECYCLE_EVENTS.hide, listener)
}

/**
 * 注册可见性变化回调。移动端切后台、锁屏、下拉通知栏都可能触发 hidden，
 * 这是移动端替代 unload 的可靠信号；回调只在状态变为 hidden 时触发。
 */
export function onVisibilityHidden(handler, target) {
  const doc = target || (typeof document !== 'undefined' ? document : null)
  if (!doc || typeof doc.addEventListener !== 'function' || typeof handler !== 'function') return () => {}
  const listener = () => {
    if (doc.visibilityState === 'hidden') handler({ visibilityState: 'hidden' })
  }
  doc.addEventListener(LIFECYCLE_EVENTS.visibility, listener)
  return () => doc.removeEventListener(LIFECYCLE_EVENTS.visibility, listener)
}

/**
 * 上报「即将离开页面」的诊断数据。优先使用 sendBeacon（不受页面销毁影响）；
 * 不支持时返回 false，由调用方决定是否降级，绝不回退到 unload 里发异步请求。
 */
export function beacon(url, payload) {
  const nav = typeof navigator !== 'undefined' ? navigator : null
  if (!nav || typeof nav.sendBeacon !== 'function') return false
  try {
    return nav.sendBeacon(url, payload)
  } catch {
    return false
  }
}
