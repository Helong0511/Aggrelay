/**
 * 标准列表 Composable —— 默认键集游标（keyset / seek）分页。
 *
 * 为什么默认不用 OFFSET 页码：
 *   - 翻页期间有插入/删除时，OFFSET 是「相对位置」，会漂移导致漏数或重复；
 *   - 深分页需要数据库跳过前面所有行，页数越大越慢；
 *   - 页大小或页码中途变化、COUNT 与列表口径不一致、批量同步按页码循环，
 *     都会让结果集出现缺口或重复；
 *   - 直接缓存「第 N 页」结果在写入后会立刻过期且难以失效。
 *
 * 约定（游标模式，与后端 limit / cursor / next_cursor 契约一致）：
 *   - 请求参数：limit + cursor（首页不带）+ filters
 *   - 响应：{ items, next_cursor }；兼容 { data, next_cursor }
 *   - 游标是服务端生成的不透明字符串，绑定生成它的租户与过滤条件；
 *     换筛选条件或换单页条数时必须从首页重新开始（本 Composable 自动重置）
 *   - 不缓存任何「第 N 页」结果；批量同步走 next_cursor 链，且有页数上限
 *
 * 遗留兼容：mode='offset' 仍提供 page/page_size/total，只用于对接历史接口。
 * 该模式无法避免相对位置漂移，禁止用于高并发写入或大数据量列表。
 *
 * 竞态防护：每次请求带递增序号与 AbortController，过期响应直接丢弃，
 * 避免快速翻页/改筛选时旧请求后返回并覆盖新结果。
 */

import { ref, reactive, watch, onMounted, computed } from 'vue'
import api from '../utils/request'
import logger from '../utils/logger'

/**
 * @param {string} url  列表接口地址
 * @param {object} opts
 * @param {'cursor'|'offset'} [opts.mode='cursor']
 * @param {number} [opts.pageSize=20]
 * @param {number[]} [opts.pageSizes=[10,20,50,100]]
 * @param {boolean} [opts.immediate=true]
 * @param {object} [opts.filters={}]
 * @param {number} [opts.maxPages=100] loadAll 的游标链上限，防止失控循环
 * @param {function} [opts.transform] 自定义响应转换 (res) => { items, total, nextCursor }
 */
export function useList(url, opts = {}) {
  const {
    mode = 'cursor',
    pageSize: initialPageSize = 20,
    pageSizes = [10, 20, 50, 100],
    immediate = true,
    filters: initialFilters = {},
    maxPages = 100,
    transform
  } = opts

  const items = ref([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(initialPageSize)
  const loading = ref(false)
  const error = ref(null)
  const filters = reactive({ ...initialFilters })

  // 游标链：cursor 是当前页起点，cursorStack 保存上一页起点以支持回退。
  const cursor = ref('')
  const nextCursor = ref('')
  const cursorStack = ref([])
  const requestSeq = ref(0)
  let controller = null

  const hasData = computed(() => items.value.length > 0)
  const isEmpty = computed(() => !loading.value && items.value.length === 0)
  const hasMore = computed(() => mode === 'cursor' ? Boolean(nextCursor.value) : page.value * pageSize.value < total.value)

  function normalize(res) {
    if (transform) return transform(res)
    if (Array.isArray(res)) return { items: res, totalCount: res.length, nextCursorValue: '' }
    const list = res?.items ?? res?.data ?? []
    // total 只在 offset 兼容模式使用；游标模式不依赖 COUNT，避免计数与列表口径不一致。
    const totalCount = res?.total ?? res?.count ?? list.length
    return { items: list, totalCount, nextCursorValue: res?.next_cursor ?? '' }
  }

  function filterParams() {
    const params = {}
    for (const [k, v] of Object.entries(filters)) {
      if (v !== '' && v !== null && v !== undefined) params[k] = v
    }
    return params
  }

  function buildParams(activeCursor = cursor.value) {
    const params = filterParams()
    if (mode === 'cursor') {
      params.limit = pageSize.value
      if (activeCursor) params.cursor = activeCursor
    } else {
      params.page = page.value
      params.page_size = pageSize.value
    }
    return params
  }

  /** 重置到首页：任何筛选条件或页大小变化都必须调用，避免游标脱离原查询条件。 */
  function resetCursorChain() {
    cursor.value = ''
    nextCursor.value = ''
    cursorStack.value = []
    page.value = 1
  }

  async function load() {
    const seq = ++requestSeq.value
    if (controller) controller.abort()
    controller = typeof AbortController !== 'undefined' ? new AbortController() : null
    loading.value = true
    error.value = null
    const started = Date.now()
    try {
      const config = { params: buildParams() }
      if (controller) config.signal = controller.signal
      const res = await api.get(url, config)
      if (seq !== requestSeq.value) return
      const { items: list, totalCount, nextCursorValue } = normalize(res)
      items.value = list
      total.value = totalCount
      nextCursor.value = mode === 'cursor' ? nextCursorValue : ''
      // 调试日志保持语言无关（英文技术字段），避免与 i18n 的 t 命名冲突。
      logger.debug('list', `${url} mode=${mode} loaded=${list.length}/${totalCount} in ${Date.now() - started}ms`)
    } catch (e) {
      if (seq !== requestSeq.value || e?.code === 'ERR_CANCELED' || e?.name === 'CanceledError') return
      error.value = e
      items.value = []
      total.value = 0
      nextCursor.value = ''
    } finally {
      if (seq === requestSeq.value) loading.value = false
    }
  }

  /** 下一页（游标模式）：压入当前起点后跳到服务端给出的下一页游标。 */
  async function next() {
    if (mode === 'cursor') {
      if (!nextCursor.value) return
      cursorStack.value.push(cursor.value)
      cursor.value = nextCursor.value
      nextCursor.value = ''
    } else {
      if (!hasMore.value) return
      page.value += 1
    }
    await load()
  }

  /** 上一页（游标模式）：从游标链弹回，不重新计算 OFFSET。 */
  async function prev() {
    if (mode === 'cursor') {
      if (cursorStack.value.length === 0) return
      cursor.value = cursorStack.value.pop()
      nextCursor.value = ''
    } else {
      if (page.value <= 1) return
      page.value -= 1
    }
    await load()
  }

  /** 搜索：条件变化必须重置游标链并回到首页。 */
  function search() {
    resetCursorChain()
    load()
  }

  /** 重置：清空筛选 + 回到首页。 */
  function reset() {
    for (const k of Object.keys(filters)) filters[k] = ''
    resetCursorChain()
    load()
  }

  /** 删除行后安全分页（仅 offset 兼容模式需要按总数回退）。 */
  async function afterDelete(deletedCount = 1) {
    if (mode === 'cursor') {
      // 键集游标不受删除影响：直接重载当前页，锚点是排序位置而非行号。
      await load()
      return
    }
    const remaining = total.value - deletedCount
    const maxPage = Math.max(1, Math.ceil(remaining / pageSize.value))
    if (page.value > maxPage) page.value = maxPage
    await load()
  }

  /**
   * 批量同步：沿 next_cursor 链遍历，禁止用「页码递增循环」。
   * 返回累计结果；达到 maxPages 上限时停止并告警，避免失控请求。
   */
  async function loadAll() {
    if (mode !== 'cursor') {
      logger.warn('list', `${url} loadAll requires cursor mode; offset mode is unsafe for batch sync`)
      return [...items.value]
    }
    const accumulated = []
    let activeCursor = ''
    for (let i = 0; i < maxPages; i++) {
      const res = await api.get(url, { params: buildParams(activeCursor) })
      const { items: list, nextCursorValue } = normalize(res)
      accumulated.push(...list)
      if (!nextCursorValue) return accumulated
      activeCursor = nextCursorValue
    }
    logger.warn('list', `${url} loadAll stopped at maxPages=${maxPages}`)
    return accumulated
  }

  watch([page, pageSize], (val, old) => {
    // 页大小变化必须回到首页：游标绑定过滤条件但不绑定 limit，
    // 仍要重置链以避免用户拿着旧页的语义继续翻页。
    if (val[1] !== old[1]) {
      resetCursorChain()
      load()
      return
    }
    if (val[0] !== old[0] && mode === 'offset') load()
  })

  if (immediate) onMounted(load)

  return {
    items, total, page, pageSize, pageSizes, loading, error, filters,
    hasData, isEmpty, hasMore, cursor, nextCursor, mode,
    load, next, prev, search, reset, afterDelete, loadAll, resetCursorChain
  }
}
