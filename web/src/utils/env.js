/**
 * 运行时环境判定：决定「测试环境」徽标是否可见，只影响 UI 呈现。
 *
 * 默认规则见 env-core.js：仅「本机 Windows 浏览器 + 无域名的本机回环地址」显示徽标。
 * 测试服务器（IP 访问）、正式域名、移动端 / 非 Windows 客户端一律不显示；
 * 即使未配置任何构建期变量，也不会把所有访问都标成测试环境。
 *
 * 母版不写死任何部署域名：在 .env 或构建环境中设置
 *   VITE_PROD_HOSTS=your-domain.com,www.your-domain.com
 * 命中的 host 永不显示徽标，同一套代码可派生到任意平台。
 */
import { shouldShowTestBadge } from './env-core'

const PROD_HOSTS = String(import.meta.env.VITE_PROD_HOSTS || '')
  .split(',')
  .map((host) => host.trim().toLowerCase())
  .filter(Boolean)

/** 读取浏览器上下文；SSR / 非浏览器场景明确标记不可用，徽标不显示。 */
function browserContext() {
  if (typeof window === 'undefined' || !window.location) return { available: false }
  const nav = window.navigator || {}
  return {
    available: true,
    hostname: window.location.hostname || '',
    platform: nav.platform || '',
    userAgentDataPlatform: nav.userAgentData?.platform || '',
    userAgent: nav.userAgent || '',
    prodHosts: PROD_HOSTS
  }
}

/** 是否显示「测试环境」徽标（不代表服务端部署档位，禁止用于安全决策）。 */
export function isTestEnvironment() {
  return shouldShowTestBadge(browserContext())
}

/** 兼容旧 API：语义是「不显示测试徽标」，不代表已部署到生产。 */
export function isProduction() {
  return !isTestEnvironment()
}

// 环境徽标文案由调用方经 src/i18n 的 testEnv 键渲染，此处不再硬编码单一语言。
