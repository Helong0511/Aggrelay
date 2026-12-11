/**
 * 前端多语言框架 —— 与后端 internal/i18n 与 httpx.LanguageMiddleware 共用同一套契约。
 *
 * 契约（不可随意改名，否则后端协商失效）：
 *   - 语言标签：BCP 47（zh-CN / en），内置目录以稳定语义键为索引
 *   - 选择优先级：URL ?lang= > localStorage > Cookie > 浏览器语言 > 默认语言
 *   - 请求头：Accept-Language 与 X-Aggrelay-Lang（后端据此选择错误提示语言）
 *   - 响应头：Content-Language + Vary: Accept-Language（由后端写入）
 *   - 持久化键：aggrelay_lang（localStorage 与 Cookie 同名）
 *
 * 扩展新语言：调用 registerMessages('ja-JP', { ...与 zh-CN 完全相同的键集... })，
 * 随后语言下拉会自动出现该语言。未登记的语言恒等回退到默认语言，不改变既有行为。
 *
 * 译文注入一律使用 Vue 模板插值（等价于 textContent），禁止 v-html 注入译文。
 *
 * 两套目录（键空间互不重叠，t() 按此顺序查找）：
 *   1. messages[lang]      —— 语义键（loginTitle / dashboard …），中英文成对，用于框架级文案。
 *   2. TEXT_CATALOG[lang]  —— 中文源文案作键（'创建时间' …），用于全站业务文案。
 *      默认语言 zh-CN 不需要条目：查不到译文时恒等回退到键本身，行为与迁移前完全一致。
 *      含动态值的文案使用 {p0}/{p1} 占位符，调用方传 t(key, { p0: value })。
 *
 * 扩展新语言的顺序：先 registerMessages(tag, 语义键表)，再 registerTextMessages(tag, 业务键表)；
 * 两者都强制键集一致，否则拒绝注册，避免出现半翻译界面。
 */

import { ref, computed } from 'vue'
import { TEXT_CATALOG } from './text-catalog'
import { lookupText, validateCatalog } from './core'

/** 默认语言与后端 Config.I18n.DefaultLanguage 的零值保持一致。 */
export const DEFAULT_LANGUAGE = 'zh-CN'
/** 内置语言；registerMessages 可向此数组追加新语言。 */
export const SUPPORTED_LANGUAGES = ['zh-CN', 'en']
export const LANGUAGE_STORAGE_KEY = 'aggrelay_lang'
export const LANGUAGE_COOKIE_KEY = 'aggrelay_lang'
export const LANGUAGE_QUERY_PARAM = 'lang'
export const LANGUAGE_HEADER = 'Accept-Language'
export const LANGUAGE_OVERRIDE_HEADER = 'X-Aggrelay-Lang'
export const CONTENT_LANGUAGE_HEADER = 'Content-Language'

/**
 * 消息目录：每种语言的键集必须完全一致，dir 用于 RTL 布局预留。
 * 新增键时必须同步所有语言，G7 门禁会校验键集一致性。
 */
const messages = {
  'zh-CN': {
    dir: 'ltr',
    pageTitle: 'Aggrelay · 登录',
    loginTitle: 'Aggrelay 管理后台',
    logoSub: '管理后台',
    subtitle: '租户管理 · 文件中心 · 任务协作',
    brandSub: '统一后端能力平台',
    tenantLabel: '租户 ID',
    usernameLabel: '用户名',
    passwordLabel: '密码',
    tenantPlaceholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
    usernamePlaceholder: '请输入用户名',
    passwordPlaceholder: '请输入密码',
    submit: '登 录',
    submitting: '登录中…',
    login: '登录',
    register: '申请注册',
    notFound: '页面不存在',
    errRequired: '请填写用户名、密码和租户 ID',
    errRequiredLogin: '请输入用户名',
    errRequiredPassword: '请输入密码',
    errUUID: '租户 ID 格式不正确（应为 UUID）',
    loginSuccess: '登录成功',
    success: '登录成功 ✓',
    failPrefix: '登录失败',
    networkError: '网络错误',
    copyToken: '复制 Token',
    copied: '已复制 ✓',
    switchLabel: 'Switch language',
    switchText: 'EN',
    noAccount: '还没有账号？',
    registerLink: '申请注册',
    loginTip: '连续登录失败会暂时锁定账户或来源地址，到期后自动解除。需要提前解除时，请联系超级管理员在「登录与注册」中处理。',
    registerTip: '注册后需管理员审核通过方可登录，系统会记录注册时间与来源地址。',
    dashboard: '控制台',
    files: '文件中心',
    tasks: '任务中心',
    notifications: '通知中心',
    users: '用户管理',
    accessSecurity: '登录与注册',
    roles: '角色管理',
    permissions: '权限策略',
    auditLogs: '审计与设置',
    home: '首页',
    consoleTitle: '控制台',
    notLoggedIn: '未登录',
    testEnv: '测试环境',
    prodEnv: 'Aggrelay 后台',
    openMenu: '打开菜单',
    languageLabel: '语言',
    languageName: '简体中文',
    myAccount: '我的账号',
    logout: '退出登录',
    logoutTitle: '退出登录',
    logoutConfirm: '确定要退出登录吗？',
    logoutSuccess: '已退出登录',
    accountTitle: '我的账号',
    usernameField: '用户名',
    tokenExpiry: '令牌过期',
    displayTimezone: '显示时区',
    okText: '知道了',
    tzSwitched: '已切换显示时区',
    confirmText: '确定',
    cancelText: '取消',
    // Phase 1 导航 / 权限矩阵新增的框架级语义键（业务文案统一走 TEXT_CATALOG）。
    groupWorkspace: '工作台',
    groupBusiness: '业务中心',
    groupAccess: '访问与权限',
    groupSystem: '系统管理',
    groupExtension: '扩展能力',
    groupPlatform: '平台中心',
    platform: '平台',
    platformModules: '模块目录',
    systemSettings: '系统设置',
    scheduledTasks: '定时任务',
    resourceSchedule: '资源调度',
    telegramNotify: 'Telegram 通知',
    openApi: '开放 API',
    system: '系统',
    commandPalette: '命令面板',
    forbidden: '无权访问',
    registrationReview: '注册审核',
    events: '事件中心',
    // 阶段 9 用户扩展：主体类型、谷歌验证码与其它平台授权登录。
    userExtensions: '用户扩展',
    userMfa: '谷歌验证码',
    userSecurity: '安全凭据',
    externalIdentity: '其它平台授权',
    userLifecycle: '账户生命周期'
  },
  'en': {
    dir: 'ltr',
    pageTitle: 'Aggrelay · Sign in',
    loginTitle: 'Aggrelay Console',
    logoSub: 'Console',
    subtitle: 'Tenant management · File center · Task collaboration',
    brandSub: 'Unified backend capability platform',
    tenantLabel: 'Tenant ID',
    usernameLabel: 'Username',
    passwordLabel: 'Password',
    tenantPlaceholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
    usernamePlaceholder: 'Enter your username',
    passwordPlaceholder: 'Enter your password',
    submit: 'Sign in',
    submitting: 'Signing in…',
    login: 'Sign in',
    register: 'Request access',
    notFound: 'Page not found',
    errRequired: 'Please enter tenant ID, username and password',
    errRequiredLogin: 'Username is required',
    errRequiredPassword: 'Password is required',
    errUUID: 'Invalid tenant ID (expected a UUID)',
    loginSuccess: 'Signed in',
    success: 'Signed in ✓',
    failPrefix: 'Sign-in failed',
    networkError: 'Network error',
    copyToken: 'Copy token',
    copied: 'Copied ✓',
    switchLabel: '切换语言',
    switchText: '中文',
    noAccount: 'No account yet?',
    registerLink: 'Request access',
    loginTip: 'Repeated sign-in failures temporarily lock the account or source address until the lock expires. To unlock earlier, ask a super administrator to do it in Sign-in and registration.',
    registerTip: 'An administrator must approve your registration before sign-in. Registration time and source address are recorded.',
    dashboard: 'Dashboard',
    files: 'Files',
    tasks: 'Tasks',
    notifications: 'Notifications',
    users: 'Users',
    accessSecurity: 'Sign-in and registration',
    roles: 'Roles',
    permissions: 'Permissions',
    auditLogs: 'Audit & settings',
    home: 'Home',
    consoleTitle: 'Console',
    notLoggedIn: 'Not signed in',
    testEnv: 'Test environment',
    prodEnv: 'Aggrelay Console',
    openMenu: 'Open menu',
    languageLabel: 'Language',
    languageName: 'English',
    myAccount: 'My account',
    logout: 'Sign out',
    logoutTitle: 'Sign out',
    logoutConfirm: 'Are you sure you want to sign out?',
    logoutSuccess: 'Signed out',
    accountTitle: 'My account',
    usernameField: 'Username',
    tokenExpiry: 'Token expires',
    displayTimezone: 'Display time zone',
    okText: 'OK',
    tzSwitched: 'Display time zone updated',
    confirmText: 'Confirm',
    cancelText: 'Cancel',
    groupWorkspace: 'Workspace',
    groupBusiness: 'Business',
    groupAccess: 'Access control',
    groupSystem: 'System',
    groupExtension: 'Extensions',
    groupPlatform: 'Platform',
    platform: 'Platform',
    platformModules: 'Modules',
    systemSettings: 'System settings',
    scheduledTasks: 'Scheduled tasks',
    resourceSchedule: 'Resource schedule',
    telegramNotify: 'Telegram notifications',
    openApi: 'Open API',
    system: 'System',
    commandPalette: 'Command palette',
    forbidden: 'Forbidden',
    registrationReview: 'Registration review',
    events: 'Events',
    userExtensions: 'User extensions',
    userMfa: 'Authenticator (TOTP)',
    userSecurity: 'Security credentials',
    externalIdentity: 'External sign-in',
    userLifecycle: 'Account lifecycle'
  }
}

/** 当前语言是响应式的：切换后所有使用 t() 的组件自动重渲染，无需刷新页面。 */
export const currentLanguage = ref(DEFAULT_LANGUAGE)

/** 当前语言对应的消息表，供需要整表遍历的组件使用。 */
export const activeMessages = computed(() => messages[currentLanguage.value] || messages[DEFAULT_LANGUAGE])

/** 供语言下拉渲染：{ value, label, dir }。 */
export const languageOptions = computed(() =>
  SUPPORTED_LANGUAGES.map((tag) => ({
    value: tag,
    label: messages[tag]?.languageName || tag,
    dir: messages[tag]?.dir || 'ltr'
  }))
)

/**
 * 把任意 BCP 47 写法规范化后按白名单 lookup（RFC 4647 lookup 的简化实现）。
 * 只接受已登记语言，或按主语言回退到已登记语言；不做「前缀包含」式误匹配。
 */
function resolveTag(raw) {
  if (!raw || typeof raw !== 'string') return ''
  const cleaned = raw.trim().replace(/_/g, '-')
  let canonical = ''
  try {
    canonical = Intl.getCanonicalLocales(cleaned)[0] || ''
  } catch {
    return ''
  }
  if (!canonical) return ''
  if (SUPPORTED_LANGUAGES.includes(canonical)) return canonical
  const primary = canonical.split('-')[0].toLowerCase()
  if (primary === 'zh') return 'zh-CN'
  if (primary === 'en') return 'en'
  return ''
}

function readCookie() {
  try {
    const hit = document.cookie.split(';').map((s) => s.trim()).find((s) => s.startsWith(LANGUAGE_COOKIE_KEY + '='))
    return hit ? decodeURIComponent(hit.slice(LANGUAGE_COOKIE_KEY.length + 1)) : ''
  } catch {
    return ''
  }
}

function readStored() {
  try {
    return window.localStorage.getItem(LANGUAGE_STORAGE_KEY) || ''
  } catch {
    // 隐私模式下 localStorage 不可用，静默降级到 Cookie / 浏览器语言。
    return ''
  }
}

function writeStored(tag) {
  try {
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, tag)
  } catch {
    // 同上，持久化失败不影响本次会话的语言切换。
  }
  try {
    // 后端 LanguageMiddleware 会读取同名 Cookie，使未携带请求头的静态请求也保持一致。
    document.cookie = `${LANGUAGE_COOKIE_KEY}=${encodeURIComponent(tag)}; path=/; max-age=31536000; SameSite=Lax`
  } catch {
    // 忽略 Cookie 写入异常。
  }
}

/** 应用语言到 <html lang dir>，供屏幕阅读器、字体回退与 RTL 样式使用。 */
export function applyDocumentLanguage(tag) {
  if (typeof document === 'undefined') return
  const table = messages[tag] || messages[DEFAULT_LANGUAGE]
  document.documentElement.setAttribute('lang', tag)
  document.documentElement.setAttribute('dir', table.dir || 'ltr')
  // document.title 由 App.vue 按当前路由的语义键统一渲染，避免此处写死登录页标题。
}

/** 按契约优先级探测初始语言，全部未命中时返回默认语言。 */
export function detectLanguage() {
  const candidates = []
  try {
    candidates.push(new URLSearchParams(window.location.search).get(LANGUAGE_QUERY_PARAM))
  } catch {
    // 非浏览器环境（SSR/构建期）跳过 URL 参数。
  }
  candidates.push(readStored(), readCookie())
  if (typeof navigator !== 'undefined') {
    candidates.push(navigator.language, ...(navigator.languages || []))
  }
  for (const candidate of candidates) {
    const hit = resolveTag(candidate)
    if (hit) return hit
  }
  return DEFAULT_LANGUAGE
}

/**
 * 切换语言。返回实际生效的标签；非法或未登记语言返回空字符串且不改变现状。
 * 持久化、文档属性与响应式状态在同一处更新，避免多处散落导致不一致。
 */
export function setLanguage(raw) {
  const tag = resolveTag(raw)
  if (!tag) return ''
  currentLanguage.value = tag
  writeStored(tag)
  applyDocumentLanguage(tag)
  return tag
}

/** 初始化：应用启动时调用一次。 */
export function initLanguage() {
  return setLanguage(detectLanguage())
}

/**
 * 取译文。查找顺序：语义键目录 → 当前语言的业务文案目录 → 兼容 fallback → 恒等回退到键名。
 * 恒等回退保证默认语言（zh-CN，键本身即中文原文）与迁移前逐字一致，新增键也不会造成空白界面。
 *
 * @param {string} key 语义键或中文源文案键（可含 {pN} 占位符）
 * @param {object|string} [paramsOrFallback] 占位符参数对象；传字符串时作为兼容 fallback
 */
export function t(key, paramsOrFallback) {
  return lookupText(messages, TEXT_CATALOG, currentLanguage.value, DEFAULT_LANGUAGE, key, paramsOrFallback)
}

/**
 * 注册第三种及以上语言的业务文案目录。
 * 键集必须与英文目录完全一致且译文不得残留中文，否则拒绝注册。
 * 调用前需先用 registerMessages 注册同一语言的语义键目录，使该标签进入语言白名单。
 */
export function registerTextMessages(tag, table) {
  const canonical = resolveTag(tag)
  if (!canonical) return false
  if (!validateCatalog(TEXT_CATALOG.en, table)) return false
  TEXT_CATALOG[canonical] = { ...table }
  return true
}

/** 供测试与诊断读取业务文案目录键集与译文，不暴露可写引用。 */
export function textCatalogSnapshot() {
  return JSON.parse(JSON.stringify(TEXT_CATALOG))
}

/**
 * 注册或覆盖一种语言的消息目录，用于接入第三种及以上语言。
 * 键集必须与默认语言完全一致，否则拒绝注册并返回 false，避免运行时出现半翻译界面。
 */
export function registerMessages(tag, table) {
  const canonical = resolveTag(tag)
  if (!canonical || !table || typeof table !== 'object') return false
  const base = Object.keys(messages[DEFAULT_LANGUAGE]).sort().join('|')
  const incoming = Object.keys(table).sort().join('|')
  if (base !== incoming) return false
  messages[canonical] = { ...table }
  if (!SUPPORTED_LANGUAGES.includes(canonical)) SUPPORTED_LANGUAGES.push(canonical)
  return true
}

/** 供测试与诊断读取内置目录，不暴露可写引用。 */
export function catalogSnapshot() {
  return JSON.parse(JSON.stringify(messages))
}
