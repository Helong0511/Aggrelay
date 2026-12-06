/* 移动端仿真回归：本地 + 指定远端，移动/桌面双视口。
 * 母版不内置任何账号口令或部署域名，全部由环境变量注入：
 *   AGGRELAY_TEST_USER / AGGRELAY_TEST_PASSWORD  测试账号（口令必须显式提供）
 *   AGGRELAY_WEB_BASE_URL                        远端地址，未设置则跳过远端用例
 *   AGGRELAY_LOCAL_BASE_URL                     本地地址，默认 http://localhost:5173
 *   AGGRELAY_EDGE_PATH                          本机 Edge/Chrome 可执行文件
 *
 * 环境徽标规则（见 src/utils/env-core.js）：仅「Windows 客户端 + 无域名的本机回环地址」显示。
 * 因此本地桌面（Windows UA）期望显示；本地移动仿真（iPhone UA）、任何远端 IP/域名均不显示。
 * 若把 AGGRELAY_LOCAL_BASE_URL 改成局域网 IP 或域名，本地桌面用例也应为不显示。
 */
const { chromium } = require('playwright-core')
const fs = require('fs')
const path = require('path')

const EDGE = process.env.AGGRELAY_EDGE_PATH || 'C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe'
const ADMIN = {
  user: process.env.AGGRELAY_TEST_USER || 'admin',
  pass: process.env.AGGRELAY_TEST_PASSWORD || ''
}
const REMOTE_BASE = (process.env.AGGRELAY_WEB_BASE_URL || '').replace(/\/+$/, '')
const LOCAL_BASE = (process.env.AGGRELAY_LOCAL_BASE_URL || 'http://localhost:5173').replace(/\/+$/, '')
const SHOTS = path.join(__dirname, 'shots')
fs.mkdirSync(SHOTS, { recursive: true })

const results = []
function report(name, ok, detail) {
  results.push({ name, ok, detail: detail || '' })
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  | ' + detail : ''}`)
}

const WINDOWS_UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36'
const IPHONE_UA = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1'
// 显式指定 UA：Playwright 的 isMobile 只改视口/触摸，不改 UA，不指定会把手机仿真误判成 Windows。
const IPHONE = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true, deviceScaleFactor: 2, locale: 'zh-CN', userAgent: IPHONE_UA }
const DESKTOP = { viewport: { width: 1280, height: 800 }, locale: 'zh-CN', userAgent: WINDOWS_UA }

async function newPage(browser, ctxOpts) {
  const ctx = await browser.newContext(ctxOpts)
  const page = await ctx.newPage()
  const errors = []
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text().slice(0, 160)) })
  page.on('pageerror', (e) => errors.push('pageerror: ' + String(e).slice(0, 160)))
  return { ctx, page, errors }
}

async function login(page, base) {
  await page.goto(base + '/login', { waitUntil: 'networkidle', timeout: 45000 })
  // 用 autocomplete 属性而非中文 placeholder 定位，保证切换语言后用例仍可执行。
  await page.fill('input[autocomplete="username"]', ADMIN.user)
  await page.fill('input[autocomplete="current-password"]', ADMIN.pass)
  await page.click('.submit-btn')
  await page.waitForURL('**/dashboard', { timeout: 30000 })
  await page.waitForTimeout(800)
}

async function checkNoHScroll(page, vpW, label) {
  const sw = await page.evaluate(() => document.documentElement.scrollWidth)
  report(`${label} 无横向溢出(scrollWidth<=${vpW + 5})`, sw <= vpW + 5, `scrollWidth=${sw}`)
}

async function drawerNav(page, label) {
  const burger = page.locator('.hamburger')
  report(`${label} 汉堡按钮可见`, await burger.isVisible())
  const asideVisible = await page.locator('.sidebar').isVisible().catch(() => false)
  report(`${label} 桌面侧栏隐藏`, !asideVisible, asideVisible ? '侧栏仍显示' : '')
  await burger.click()
  const drawerMenu = page.locator('.el-drawer .side-menu')
  await drawerMenu.waitFor({ state: 'visible', timeout: 5000 })
  report(`${label} 抽屉菜单打开`, true)
  await page.locator('.el-drawer .el-menu-item', { hasText: '文件中心' }).click()
  await page.waitForURL('**/files', { timeout: 10000 })
  await page.waitForTimeout(600)
  const drawerGone = await page.locator('.el-drawer .side-menu').isVisible().catch(() => false)
  report(`${label} 菜单点击后抽屉关闭且已到文件中心`, !drawerGone, 'url=' + page.url())
  const wrap = await page.evaluate(() => getComputedStyle(document.querySelector('.filter-row')).flexWrap)
  report(`${label} 筛选行 flex-wrap=wrap`, wrap === 'wrap', 'flexWrap=' + wrap)
  const btnH = await page.evaluate(() => {
    const b = document.querySelector('.filter-row .el-button')
    return b ? Math.round(b.getBoundingClientRect().height) : 0
  })
  report(`${label} 筛选按钮高度>=36px`, btnH >= 36, `height=${btnH}px`)
  await checkNoHScroll(page, 390, label)
}

async function runMobile(browser, base, tag, expectBadge) {
  const { ctx, page, errors } = await newPage(browser, { ...IPHONE })
  try {
    await page.goto(base + '/login', { waitUntil: 'domcontentloaded', timeout: 45000 })
    await page.waitForTimeout(1200)
    await page.screenshot({ path: path.join(SHOTS, `${tag}_login.png`) })
    const banner = page.locator('.env-banner')
    const bannerVisible = await banner.isVisible().catch(() => false)
    report(`${tag} 登录页徽标`, bannerVisible === expectBadge,
      bannerVisible ? '显示: ' + (await banner.textContent().catch(() => '') || '').trim() : '未显示')

    await login(page, base)
    const envTag = page.locator('.topbar .env-tag')
    const tagVisible = await envTag.isVisible().catch(() => false)
    report(`${tag} 顶栏徽标`, tagVisible === expectBadge,
      tagVisible ? '显示: ' + (await envTag.textContent()).trim() : '未显示')
    await page.screenshot({ path: path.join(SHOTS, `${tag}_dashboard.png`) })

    await drawerNav(page, tag)
    await page.screenshot({ path: path.join(SHOTS, `${tag}_files.png`) })

    // 任务中心移动端布局
    await page.locator('.hamburger').click()
    await page.locator('.el-drawer .el-menu-item', { hasText: '任务中心' }).click()
    await page.waitForURL('**/tasks', { timeout: 10000 })
    await page.waitForTimeout(600)
    await checkNoHScroll(page, 390, `${tag} 任务中心`)
    await page.screenshot({ path: path.join(SHOTS, `${tag}_tasks.png`) })

    const realErrors = errors.filter((e) => !/websocket|favicon|ERR_CONNECTION/i.test(e))
    report(`${tag} 控制台无错误`, realErrors.length === 0, realErrors.slice(0, 3).join(' || '))
  } finally {
    await ctx.close()
  }
}

async function runDesktop(browser, base, tag, expectBadge) {
  const { ctx, page, errors } = await newPage(browser, { ...DESKTOP })
  try {
    await page.goto(base + '/login', { waitUntil: 'domcontentloaded', timeout: 45000 })
    await page.waitForTimeout(1000)
    const bannerVisible = await page.locator('.env-banner').isVisible().catch(() => false)
    report(`${tag}[桌面] 登录页徽标`, bannerVisible === expectBadge)

    await login(page, base)
    const tagVisible = await page.locator('.topbar .env-tag').isVisible().catch(() => false)
    report(`${tag}[桌面] 顶栏徽标`, tagVisible === expectBadge)
    const burgerVisible = await page.locator('.hamburger').isVisible().catch(() => false)
    report(`${tag}[桌面] 汉堡隐藏`, !burgerVisible)
    const asideVisible = await page.locator('.sidebar').isVisible().catch(() => false)
    report(`${tag}[桌面] 侧栏正常显示`, asideVisible)
    const realErrors = errors.filter((e) => !/websocket|favicon|ERR_CONNECTION/i.test(e))
    report(`${tag}[桌面] 控制台无错误`, realErrors.length === 0, realErrors.slice(0, 3).join(' || '))
  } finally {
    await ctx.close()
  }
}

;(async () => {
  const target = process.argv[2] || 'all'
  // 凭据缺失时明确失败，避免用空密码静默跑出一堆误导性的 FAIL。
  if (!ADMIN.pass) {
    console.error('缺少 AGGRELAY_TEST_PASSWORD：请通过环境变量提供测试账号口令，母版不内置凭据。')
    process.exit(2)
  }
  if (!REMOTE_BASE && (target === 'all' || target.startsWith('prod-'))) {
    console.warn('未设置 AGGRELAY_WEB_BASE_URL，远端用例已跳过。')
  }
  const browser = await chromium.launch({ executablePath: EDGE, headless: true })
  try {
    // 期望值来自 env-core.js 的判定矩阵：本机 Windows 回环=true，其余一律 false。
    if (target === 'all' || target === 'local-mobile') await runMobile(browser, LOCAL_BASE, '本地移动', false)
    if (REMOTE_BASE && (target === 'all' || target === 'prod-mobile')) await runMobile(browser, REMOTE_BASE, '远端移动', false)
    if (target === 'all' || target === 'local-desktop') await runDesktop(browser, LOCAL_BASE, '本地', true)
    if (REMOTE_BASE && (target === 'all' || target === 'prod-desktop')) await runDesktop(browser, REMOTE_BASE, '远端', false)
  } finally {
    await browser.close()
  }
  const fails = results.filter((r) => !r.ok)
  console.log(`\n===== SUMMARY: ${results.length - fails.length}/${results.length} PASS =====`)
  if (fails.length) { console.log('FAILED ITEMS:'); fails.forEach((f) => console.log(' -', f.name, '|', f.detail)) }
  fs.writeFileSync(path.join(SHOTS, 'result.json'), JSON.stringify(results, null, 2))
})().catch((e) => { console.error('SCRIPT ERROR:', e); process.exit(1) })
