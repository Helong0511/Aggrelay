<template>
  <el-dialog
    v-model="visible"
    :title="$t('快速导航')"
    width="480px"
    align-center
    @opened="focusInput"
    @closed="reset"
  >
    <el-input
      ref="inputRef"
      v-model="query"
      :placeholder="$t('搜索菜单')"
      clearable
      :prefix-icon="Search"
      @keydown.down.prevent="move(1)"
      @keydown.up.prevent="move(-1)"
      @keydown.enter.prevent="choose"
    />
    <div class="palette-list">
      <button
        v-for="(item, idx) in filtered"
        :key="item.path"
        type="button"
        class="palette-item"
        :class="{ active: idx === activeIndex }"
        @click="go(item)"
        @mouseenter="activeIndex = idx"
      >
        <el-icon><component :is="item.icon" /></el-icon>
        <span class="palette-label">{{ t(item.labelKey) }}</span>
        <span class="palette-group">{{ t(item.group) }}</span>
      </button>
      <div v-if="!filtered.length" class="palette-empty">{{ $t('没有匹配的菜单') }}</div>
    </div>
    <template #footer>
      <span class="palette-tip">{{ $t('↑↓ 选择 · Enter 打开 · Esc 关闭 · Ctrl/Cmd+K 唤起') }}</span>
    </template>
  </el-dialog>
</template>

<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { Search } from '@element-plus/icons-vue'
import { t } from '../i18n'
import { useAuthStore } from '../stores/auth'
import { NAV_ITEMS, isNavVisible } from '../config/navigation'

const props = defineProps({ modelValue: { type: Boolean, default: false } })
const emit = defineEmits(['update:modelValue'])
const router = useRouter()
const auth = useAuthStore()

const visible = computed({
  get: () => props.modelValue,
  set: (value) => emit('update:modelValue', value)
})
const query = ref('')
const activeIndex = ref(0)
const inputRef = ref(null)

// 只列出当前用户可见的菜单；权限未加载时与侧栏保持同样的「交后端兜底」语义。
const available = computed(() => NAV_ITEMS.filter((item) => isNavVisible(item, auth.can)))
const filtered = computed(() => {
  const needle = query.value.trim().toLowerCase()
  if (!needle) return available.value
  return available.value.filter((item) =>
    t(item.labelKey).toLowerCase().includes(needle) ||
    t(item.group).toLowerCase().includes(needle) ||
    item.path.toLowerCase().includes(needle)
  )
})

watch(filtered, () => { activeIndex.value = 0 })

function move(delta) {
  const count = filtered.value.length
  if (!count) return
  activeIndex.value = (activeIndex.value + delta + count) % count
}
function choose() {
  const item = filtered.value[activeIndex.value]
  if (item) go(item)
}
function go(item) {
  visible.value = false
  router.push(item.path)
}
function focusInput() { nextTick(() => inputRef.value?.focus?.()) }
function reset() { query.value = ''; activeIndex.value = 0 }

function onKeydown(event) {
  if ((event.ctrlKey || event.metaKey) && (event.key === 'k' || event.key === 'K')) {
    event.preventDefault()
    visible.value = !visible.value
  }
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onKeydown))
</script>

<style scoped>
.palette-list { margin-top: 12px; max-height: 320px; overflow-y: auto; }
.palette-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 44px;
  padding: 8px 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--fg-primary);
  font-size: 14px;
  text-align: left;
  cursor: pointer;
}
.palette-item:hover, .palette-item.active { background: var(--primary-soft); }
.palette-item:focus-visible { outline: 2px solid var(--primary); outline-offset: -2px; }
.palette-label { flex: 1; }
.palette-group { color: var(--fg-muted); font-size: 12px; }
.palette-empty { padding: 28px 0; text-align: center; color: var(--fg-muted); font-size: 13px; }
.palette-tip { color: var(--fg-muted); font-size: 12px; }
</style>
