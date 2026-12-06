/**
 * v-permission —— 统一的按钮级权限显隐。
 *
 * 用法：v-permission="{ object: '/api/v1/users', action: 'POST' }"
 * 权限尚未从 /auth/me 加载时不隐藏（交服务端 403 兜底，避免刷新瞬间误隐藏），
 * 加载完成后随 store 变化重新求值。隐藏只是 UI 呈现，服务端 permitted() 才是授权边界。
 */
import { watch } from 'vue'
import { useAuthStore } from '../stores/auth'

function apply(el, binding) {
  const auth = useAuthStore()
  const need = binding.value
  if (!need || !need.object || !need.action) return
  const allowed = auth.permissions === null ? true : auth.can(need.object, need.action)
  el.style.display = allowed ? '' : 'none'
  if (allowed) el.removeAttribute('aria-hidden')
  else el.setAttribute('aria-hidden', 'true')
}

export const permissionDirective = {
  mounted(el, binding) {
    const auth = useAuthStore()
    apply(el, binding)
    el.__stopPermissionWatch = watch(() => auth.permissions, () => apply(el, binding))
  },
  updated(el, binding) { apply(el, binding) },
  unmounted(el) {
    el.__stopPermissionWatch?.()
    delete el.__stopPermissionWatch
  }
}
