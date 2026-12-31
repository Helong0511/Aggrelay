/**
 * 日志系统 — 分级输出 + 可扩展
 *
 * 级别（从低到高）：
 *   TRACE   — 追踪调用链，默认关闭
 *   DEBUG   — 开发期调试信息，生产默认关闭
 *   INFO    — 正常业务流程关键节点（登录/登出/创建/删除）
 *   WARN    — 异常但可恢复（Token 过期 1 次、API 500 重试）
 *   ERROR   — 业务失败（登录密码错、创建失败）
 *   FATAL   — 不可恢复（路由守卫失败、关键 API 不可用）
 *
 * 输出：
 *   CONSOLE  — 浏览器 console（生产环境自动压缩）
 *   MEMORY   — 环形缓冲区，存最近 500 条，可导出（F12 → console.log(logger.dump())）
 *   REMOTE   — 可注入上报函数，批量发后端（预留）
 *
 * 使用：
 *   import logger from '@/utils/logger'
 *   logger.info('用户登录', { userId, duration })
 *   logger.error('API 失败', { url, status, retryCount })
 */

const LEVELS = { TRACE: 0, DEBUG: 1, INFO: 2, WARN: 3, ERROR: 4, FATAL: 5 }
const LEVEL_NAMES = Object.keys(LEVELS)

// 生产环境默认只输出 INFO+，开发环境 DEBUG+
const IS_PROD = import.meta.env.PROD
const DEFAULT_MIN_LEVEL = IS_PROD ? LEVELS.INFO : LEVELS.DEBUG
const MEMORY_CAPACITY = 500

class Logger {
  constructor() {
    this.minLevel = DEFAULT_MIN_LEVEL
    this.buffer = []      // [{ level, ts, tag, msg, data }]
    this.remoteReporter = null
  }

  setLevel(lvl) {
    if (LEVELS[lvl] !== undefined) this.minLevel = LEVELS[lvl]
  }

  /** 注入远程上报函数：(entries[]) => Promise<void> */
  setRemoteReporter(fn) { this.remoteReporter = fn }

  _push(level, tag, msg, data) {
    const entry = {
      level,
      levelName: LEVEL_NAMES[level],
      ts: new Date().toISOString(),
      tag,
      msg: String(msg),
      data: data === undefined ? null : data
    }

    // Memory ring buffer
    this.buffer.push(entry)
    if (this.buffer.length > MEMORY_CAPACITY) this.buffer.shift()

    // Console output (respects minLevel)
    if (level >= this.minLevel) this._console(entry)

    // Remote batch flush (only WARN+)
    if (level >= LEVELS.WARN && this.remoteReporter) {
      // 远程上报为旁路能力，失败不得影响内存环形缓冲与主业务流程。
      try { this.remoteReporter([entry]) } catch (err) {
        console.warn('[logger] remote report failed', err)
      }
    }
  }

  _console(e) {
    const t = `[${e.levelName}] ${e.ts} [${e.tag}] ${e.msg}`
    const c = console
    switch (e.level) {
      case LEVELS.TRACE: IS_PROD || c.debug(t, e.data ?? ''); break
      case LEVELS.DEBUG: IS_PROD || c.log(t, e.data ?? ''); break
      case LEVELS.INFO: c.info(t, e.data ?? ''); break
      case LEVELS.WARN: c.warn(t, e.data ?? ''); break
      case LEVELS.ERROR: c.error(t, e.data ?? ''); break
      case LEVELS.FATAL: c.error(t, e.data ?? ''); break
    }
  }

  trace(tag, msg, data) { this._push(LEVELS.TRACE, tag, msg, data) }
  debug(tag, msg, data) { this._push(LEVELS.DEBUG, tag, msg, data) }
  info(tag, msg, data)  { this._push(LEVELS.INFO,  tag, msg, data) }
  warn(tag, msg, data)  { this._push(LEVELS.WARN,  tag, msg, data) }
  error(tag, msg, data) { this._push(LEVELS.ERROR, tag, msg, data) }
  fatal(tag, msg, data) { this._push(LEVELS.FATAL, tag, msg, data) }

  /** F12 控制台导出：logger.dump() 复制到剪贴板 */
  dump() {
    const text = this.buffer.map(e =>
      `[${e.levelName}] ${e.ts} [${e.tag}] ${e.msg}${e.data != null ? ' ' + JSON.stringify(e.data) : ''}`
    ).join('\n')
    if (navigator.clipboard) navigator.clipboard.writeText(text).catch(() => {})
    return text
  }

  /** 清空内存 buffer */
  clear() { this.buffer = [] }
}

const logger = new Logger()
export default logger
export { LEVELS }
