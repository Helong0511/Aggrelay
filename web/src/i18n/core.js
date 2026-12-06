/**
 * 多语言查找内核 —— 不依赖 vue / DOM / node_modules，可由 Node 直接 import 做契约测试。
 *
 * 抽出的原因：G8 门禁必须在 CI 未安装前端依赖的情况下，仍能对「查找顺序、恒等回退、
 * 占位符替换、目录键集校验」做真实运行时断言，而不是只做源码静态扫描。
 */

/** 提取字符串中全部 {pN} 占位符并排序，用于校验译文与键的参数集合一致。 */
export function placeholders(text) {
  return (String(text).match(/\{p\d+\}/g) || []).sort()
}

/** 稳定的键集指纹，用于要求每种语言的键集与基准语言完全一致。 */
export function catalogKeySet(table) {
  return Object.keys(table).sort().join('|')
}

/**
 * 按「语义键目录 → 当前语言业务目录 → 兼容 fallback → 恒等回退」的顺序取译文。
 * 恒等回退是默认语言（键本身即中文原文）行为等价的关键：查不到译文时返回 key 本身。
 */
export function lookupText(messages, textCatalog, lang, defaultLang, key, paramsOrFallback) {
  const table = messages[lang] || messages[defaultLang] || {}
  let text
  if (Object.prototype.hasOwnProperty.call(table, key)) {
    text = table[key]
  } else if (lang !== defaultLang && textCatalog[lang] &&
             Object.prototype.hasOwnProperty.call(textCatalog[lang], key)) {
    text = textCatalog[lang][key]
  } else if (typeof paramsOrFallback === 'string') {
    text = paramsOrFallback
  } else {
    text = key
  }
  if (paramsOrFallback && typeof paramsOrFallback === 'object' && typeof text === 'string') {
    for (const [name, value] of Object.entries(paramsOrFallback)) {
      text = text.split(`{${name}}`).join(String(value))
    }
  }
  return text
}

/**
 * 校验新增语言目录：键集一致、译文非空且确实已翻译、占位符集合一致。
 * 不禁止 CJK 字符本身 —— 日语等语言的译文合法包含汉字。
 */
export function validateCatalog(baseTable, incoming) {
  if (!incoming || typeof incoming !== 'object') return false
  if (catalogKeySet(baseTable) !== catalogKeySet(incoming)) return false
  return Object.entries(incoming).every(([key, value]) =>
    typeof value === 'string' &&
    value.trim() !== '' &&
    value !== key &&
    placeholders(key).join('|') === placeholders(value).join('|')
  )
}
