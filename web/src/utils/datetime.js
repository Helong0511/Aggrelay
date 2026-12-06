/**
 * 时区与时间格式化工具
 *
 * 约定：
 *   - 后端所有时间均为 UTC 绝对时间（RFC3339 / TIMESTAMPTZ）。
 *   - 展示时统一按用户选择的时区换算，原始数据不改变。
 *   - 需要传给后端的查询时间，使用 toUTCISO 转成 UTC ISO 字符串。
 *   - TIMEZONES 的 label 是函数而非字符串：语言切换后必须重新求值，
 *     否则下拉框会停留在模块加载时的语言。模板里用 tz.label()。
 */
import { t } from '../i18n'
import { ref } from 'vue'

const TZ_KEY = 'aggrelay_timezone'

export const TIMEZONES = [
  { value: 'Asia/Shanghai', label: () => t('中国标准时间 (UTC+8)') },
  { value: 'Asia/Hong_Kong', label: () => t('香港时间 (UTC+8)') },
  { value: 'Asia/Taipei', label: () => t('台北时间 (UTC+8)') },
  { value: 'Asia/Tokyo', label: () => t('日本时间 (UTC+9)') },
  { value: 'Asia/Singapore', label: () => t('新加坡时间 (UTC+8)') },
  { value: 'UTC', label: () => t('协调世界时 (UTC)') },
  { value: 'Europe/London', label: () => t('伦敦时间') },
  { value: 'Europe/Berlin', label: () => t('柏林时间') },
  { value: 'America/New_York', label: () => t('纽约时间') },
  { value: 'America/Los_Angeles', label: () => t('洛杉矶时间') },
  { value: 'Australia/Sydney', label: () => t('悉尼时间') }
]

/** 浏览器检测到的时区，失败时回退 UTC。 */
export function detectTimezone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
}

function loadTimezone() {
  const saved = localStorage.getItem(TZ_KEY)
  if (saved) {
    try {
      new Intl.DateTimeFormat('zh-CN', { timeZone: saved })
      return saved
    } catch {
      localStorage.removeItem(TZ_KEY)
    }
  }
  return detectTimezone()
}

/** 全局响应式时区。 */
export const timezone = ref(loadTimezone())

/** 设置并持久化时区。 */
export function setTimezone(tz) {
  if (!tz) return
  try {
    new Intl.DateTimeFormat('zh-CN', { timeZone: tz })
  } catch {
    return
  }
  timezone.value = tz
  localStorage.setItem(TZ_KEY, tz)
}

function toDate(value) {
  if (value === null || value === undefined || value === '') return null
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

/** 按用户时区格式化日期时间（默认精确到秒）。 */
export function formatDateTime(value, options = {}) {
  const date = toDate(value)
  if (!date) return '—'
  const tz = options.timezone || timezone.value
  const withSeconds = options.withSeconds !== false
  try {
    return new Intl.DateTimeFormat('zh-CN', {
      timeZone: tz,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      ...(withSeconds ? { second: '2-digit' } : {}),
      hour12: false
    }).format(date).replace(/\//g, '-')
  } catch {
    return date.toLocaleString()
  }
}

/** 只格式化日期部分。 */
export function formatDate(value, options = {}) {
  const date = toDate(value)
  if (!date) return '—'
  const tz = options.timezone || timezone.value
  try {
    return new Intl.DateTimeFormat('zh-CN', {
      timeZone: tz,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit'
    }).format(date).replace(/\//g, '-')
  } catch {
    return date.toLocaleDateString()
  }
}

/** 本地时间/日期对象 → UTC ISO 字符串，用于后端查询参数。 */
export function toUTCISO(value) {
  const date = toDate(value)
  return date ? date.toISOString() : ''
}

/** 当前时区的短标签，例如 UTC+8。 */
export function timezoneOffsetLabel(tz = timezone.value) {
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      timeZoneName: 'shortOffset'
    }).formatToParts(new Date())
    return parts.find(p => p.type === 'timeZoneName')?.value || tz
  } catch {
    return tz
  }
}

export default {
  TIMEZONES,
  timezone,
  setTimezone,
  detectTimezone,
  formatDateTime,
  formatDate,
  toUTCISO,
  timezoneOffsetLabel
}
