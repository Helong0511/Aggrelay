// 构建后混淆：对业务 chunk 做高强度 JS 混淆，跳过第三方大包（混淆收益低且体积暴涨）。
// 用法：node scripts/obfuscate.mjs（vite build 之后运行）
import fs from 'node:fs'
import path from 'node:path'
import JavaScriptObfuscator from 'javascript-obfuscator'

const distDir = path.resolve('dist/assets')
const SKIP_PATTERNS = [/element-plus/i, /vue-vendor/i]
const MAX_SIZE = 600 * 1024 // 超过 600KB 的第三方 chunk 跳过

const options = {
  compact: true,
  controlFlowFlattening: true,
  controlFlowFlatteningThreshold: 0.4,
  deadCodeInjection: false,
  debugProtection: false,
  disableConsoleOutput: true,
  identifierNamesGenerator: 'hexadecimal',
  renameGlobals: false,
  selfDefending: true,
  simplify: true,
  splitStrings: true,
  splitStringsChunkLength: 10,
  stringArray: true,
  stringArrayEncoding: ['base64'],
  stringArrayRotate: true,
  stringArrayShuffle: true,
  stringArrayThreshold: 0.8,
  unicodeEscapeSequence: false,
  sourceMap: false
}

if (!fs.existsSync(distDir)) {
  console.error('dist/assets 不存在，请先执行 vite build')
  process.exit(1)
}

let obfuscated = 0
let skipped = 0
let before = 0
let after = 0

for (const name of fs.readdirSync(distDir)) {
  if (!name.endsWith('.js')) continue
  if (SKIP_PATTERNS.some((re) => re.test(name))) {
    skipped++
    continue
  }
  const file = path.join(distDir, name)
  const stat = fs.statSync(file)
  if (stat.size > MAX_SIZE) {
    skipped++
    continue
  }
  const code = fs.readFileSync(file, 'utf8')
  const result = JavaScriptObfuscator.obfuscate(code, options).getObfuscatedCode()
  fs.writeFileSync(file, result)
  before += stat.size
  after += Buffer.byteLength(result)
  obfuscated++
  console.log(`obfuscated ${name}: ${stat.size} -> ${Buffer.byteLength(result)} bytes`)
}

console.log(`done: obfuscated=${obfuscated} skipped=${skipped} total=${before}->${after}`)
