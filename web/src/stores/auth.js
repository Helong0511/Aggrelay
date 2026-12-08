import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import api from '../utils/request'

const TOKEN_KEY = 'aggrelay_token'
const USER_KEY = 'aggrelay_user'
const TENANT_KEY = 'aggrelay_tenant'

/**
 * 会话级存储：关闭浏览器（标签页会话结束）后令牌失效，避免本地持久登录。
 * 同时清掉历史 localStorage 中的同名键，防止旧版本残留令牌被继续使用。
 */
function readSession(key) {
  try {
    return sessionStorage.getItem(key) || ''
  } catch {
    return ''
  }
}

function writeSession(key, value) {
  try {
    sessionStorage.setItem(key, value)
  } catch {
    // 隐私模式等不可用时忽略；内存中的 ref 仍可支撑当前标签页。
  }
  try {
    localStorage.removeItem(key)
  } catch { /* ignore */ }
}

function clearSession(key) {
  try {
    sessionStorage.removeItem(key)
  } catch { /* ignore */ }
  try {
    localStorage.removeItem(key)
  } catch { /* ignore */ }
}

function readSessionJSON(key) {
  const raw = readSession(key)
  if (!raw) return null
  try {
    return JSON.parse(raw)
  } catch {
    return null
  }
}

// 启动时清掉旧版 localStorage 令牌，避免「关浏览器仍登录」。
;['aggrelay_token', 'aggrelay_user', 'aggrelay_tenant'].forEach((key) => {
  try {
    if (!sessionStorage.getItem(key) && localStorage.getItem(key)) {
      localStorage.removeItem(key)
    }
  } catch { /* ignore */ }
})

export const useAuthStore = defineStore('auth', () => {
  const token = ref(readSession(TOKEN_KEY))
  const user = ref(readSessionJSON(USER_KEY))
  const tenantId = ref(readSession(TENANT_KEY))
  // null 表示尚未从后端加载，避免旧会话误判为「无任何权限」
  const permissions = ref(Array.isArray(user.value?.permissions) ? user.value.permissions : null)
  const roles = ref(Array.isArray(user.value?.roles) ? user.value.roles : [])

  const isAuthenticated = computed(() => !!token.value && !isTokenExpired())

  function tokenPayload() {
    if (!token.value) return null
    try {
      const parts = token.value.split('.')
      if (parts.length !== 3) return null
      const pad = '='.repeat((4 - parts[1].length % 4) % 4)
      return JSON.parse(atob(parts[1] + pad))
    } catch { return null }
  }

  function isTokenExpired() {
    const payload = tokenPayload()
    if (!payload) return true
    return (payload.exp ?? 0) - 30 < Date.now() / 1000
  }

  /** 优先使用用户接口返回的用户名，其次读取令牌声明，避免展示 UUID。 */
  const username = computed(() => user.value?.username || tokenPayload()?.uname || '')

  /**
   * Merge /auth/me into the store. A malformed payload (proxy HTML, gateway error page)
   * must not wipe existing permissions: that would hide every guarded menu entry and
   * button even though the server would still authorize them. Missing fields keep the
   * previous value; the backend remains the only authorization boundary.
   */
  function applyMe(me) {
    if (!me || typeof me !== 'object' || Array.isArray(me)) return
    user.value = { ...(user.value || {}), ...me }
    if (Array.isArray(me.roles)) roles.value = me.roles
    if (Array.isArray(me.permissions)) permissions.value = me.permissions
    if (me.tenant_id) {
      tenantId.value = me.tenant_id
      writeSession(TENANT_KEY, me.tenant_id)
    }
    writeSession(USER_KEY, JSON.stringify(user.value))
  }

  /** 刷新当前用户信息与权限，供布局启动时同步角色变化。 */
  async function refreshMe() {
    if (!token.value) return null
    try {
      const me = await api.get('/api/v1/auth/me')
      // Only a well-shaped response may replace the permission set; otherwise keep
      // what we already have (fail-safe UI, server still enforces access).
      if (!me || typeof me !== 'object' || Array.isArray(me)) return null
      if (!Array.isArray(me.roles) || !Array.isArray(me.permissions)) return null
      applyMe(me)
      return me
    } catch { return null }
  }

  /**
   * 判断当前用户是否可对某资源执行某操作。
   * 权限尚未加载时返回 true，交由后端 403 兜底，避免刷新瞬间误隐藏。
   */
  function can(object, action) {
    if (permissions.value === null) return true
    return permissions.value.some(p => p.object === object && p.action === action)
  }

  /** 只有拿到真实访问令牌才写入会话；MFA 的 202 挑战响应绝不落 token。 */
  async function applySession(res, tenant_id, fallbackUsername) {
    if (!res || typeof res !== 'object' || typeof res.token !== 'string' || !res.token) return false
    token.value = res.token
    writeSession(TOKEN_KEY, token.value)
    if (tenant_id) {
      tenantId.value = tenant_id
      writeSession(TENANT_KEY, tenant_id)
    }
    try {
      const me = await api.get('/api/v1/auth/me')
      applyMe({ ...me, username: me.username || res.username || fallbackUsername })
    } catch {
      // auth/me might fail after login — still considered logged in
    }
    return true
  }

  async function login({ tenant_id, tenant_slug, username, password }) {
    const payload = { username, password }
    if (tenant_id) payload.tenant_id = tenant_id
    if (tenant_slug) payload.tenant_slug = tenant_slug
    const res = await api.post('/api/v1/auth/login', payload)
    // 开启谷歌验证码时后端返回 202：只有挑战票据，没有访问令牌。
    if (res && res.mfa_required && res.challenge_token) {
      return {
        mfa_required: true,
        challenge_token: res.challenge_token,
        expires_in: res.expires_in || 300,
        methods: Array.isArray(res.methods) ? res.methods : ['totp']
      }
    }
    await applySession(res, tenant_id, username)
    return res
  }

  /** 用一次性挑战票据 + 验证码（或恢复码）完成登录第二步。 */
  async function loginWithMFA({ challenge_token, code, recovery_code }) {
    const res = await api.post('/api/v1/auth/mfa/challenge', {
      challenge_token, code: code || '', recovery_code: recovery_code || ''
    })
    if (!await applySession(res, '', '')) throw new Error('invalid_mfa_response')
    return res
  }

  function logout() {
    token.value = ''
    user.value = null
    tenantId.value = ''
    permissions.value = null
    roles.value = []
    clearSession(TOKEN_KEY)
    clearSession(USER_KEY)
    clearSession(TENANT_KEY)
  }

  return { token, user, tenantId, roles, permissions, username, isAuthenticated,
    login, loginWithMFA, logout, refreshMe, can }
})
