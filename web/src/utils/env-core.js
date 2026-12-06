/**
 * 「测试环境」徽标判定内核 —— 不依赖 vue / DOM / node_modules，可由 Node 直接 import 做契约测试。
 *
 * 母版默认规则（安全优先，只做 UI 呈现判断，不参与任何权限或数据决策）：
 *   只有同时满足 ① 浏览器客户端是 Windows；② 访问地址是无域名的本机回环地址
 *   （localhost / 127.0.0.0/8 / ::1 / 0.0.0.0）时，才允许显示徽标。
 *   任何域名（含 *.localhost 这类带点名称）、公网或局域网 IP、非 Windows 客户端
 *   （移动端仿真、Linux/macOS 浏览器）一律不显示，避免测试服务器等对外环境被误标。
 *
 * 母版不写死任何部署域名：构建期 VITE_PROD_HOSTS 命中的 host 永不显示徽标，
 * 其余 host 仍必须同时满足上述两个条件，因此配置缺省也不会「全站显示测试环境」。
 */

/** 规范化 host：去 IPv6 方括号、去常见端口写法、去尾点、转小写。 */
export function normalizeHost(hostname) {
  let host = String(hostname == null ? '' : hostname).trim().toLowerCase()
  const bracketed = host.match(/^\[([^\]]+)\](?::\d+)?$/)
  if (bracketed) return bracketed[1]
  const withPort = host.match(/^([^:[\]]+):\d+$/)
  if (withPort) host = withPort[1]
  while (host.endsWith('.')) host = host.slice(0, -1)
  return host
}

/**
 * 是否无域名的本机回环地址。
 * 采用严格白名单：带点分标签的名称（哪怕以 .localhost 结尾）都视为域名，不予显示。
 */
export function isLocalLoopbackHost(hostname) {
  const host = normalizeHost(hostname)
  if (!host) return false
  if (host === 'localhost') return true
  if (/^127(?:\.\d{1,3}){3}$/.test(host)) return true
  if (host === '0.0.0.0') return true
  return host === '::1' || host === '0:0:0:0:0:0:0:1' || host === '::ffff:127.0.0.1'
}

/**
 * 是否 Windows 浏览器客户端。
 * platform / userAgentData.platform 优先；当 UA 明确指向其他平台时（移动端仿真、
 * Linux/macOS、ChromeOS）以 UA 为准判否，避免「Windows 机器上跑手机仿真」误判为 Windows。
 */
export function isWindowsClient({ platform = '', userAgentDataPlatform = '', userAgent = '' } = {}) {
  const ua = String(userAgent || '')
  if (ua && !/Windows NT/i.test(ua) && /(?:iPhone|iPad|iPod|Android|Mac OS X|Linux|CrOS)/i.test(ua)) {
    return false
  }
  const hint = String(userAgentDataPlatform || platform || '').trim()
  if (hint) return /^win/i.test(hint) || /Windows NT/i.test(hint)
  return /Windows NT/i.test(ua)
}

/**
 * 主判定：是否显示「测试环境」徽标。
 * @param {object} context 浏览器上下文；available=false 表示 SSR / 非浏览器环境。
 * @param {string|string[]} context.prodHosts 构建期显式指定的正式域名集合，命中即永不显示。
 */
export function shouldShowTestBadge({
  hostname = '',
  platform = '',
  userAgentDataPlatform = '',
  userAgent = '',
  prodHosts = [],
  available = true
} = {}) {
  if (!available) return false
  const host = normalizeHost(hostname)
  if (!host) return false
  const blocked = new Set(
    (Array.isArray(prodHosts) ? prodHosts : String(prodHosts).split(','))
      .map((entry) => normalizeHost(entry))
      .filter(Boolean)
  )
  if (blocked.has(host)) return false
  return isWindowsClient({ platform, userAgentDataPlatform, userAgent }) && isLocalLoopbackHost(host)
}
