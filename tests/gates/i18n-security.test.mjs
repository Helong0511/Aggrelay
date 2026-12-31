// G7 多区域适配与部署安全静态门禁。
// 校验「前后端语言契约一致」「前端已并入且旧登录页移除」「加固脚本参数完整且无危险动作」。
// 本门禁只验证静态结构与源码基线，不证明真实浏览器布局或目标机加固效果。
// 前端源码位于仓库内 web/；不依赖 node_modules，CI 无需安装前端依赖即可执行。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  shouldShowTestBadge, isLocalLoopbackHost, isWindowsClient, normalizeHost
} from "../../web/src/utils/env-core.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

/** 递归收集前端源码（排除依赖、构建产物与测试截图），用于禁止硬编码凭据/部署域名。 */
async function collectWebSources(directory) {
  if (!(await exists(directory))) return [];
  const entries = await readdir(path.join(root, directory), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const relative = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (["node_modules", "dist", "shots"].includes(entry.name)) continue;
      files.push(...await collectWebSources(relative));
    } else if (/\.(?:js|cjs|mjs|vue|json|html|css)$/.test(entry.name) && entry.name !== "package-lock.json") {
      files.push(relative);
    }
  }
  return files;
}

const i18nGo = await read("internal/i18n/i18n.go");
const catalogGo = await read("internal/i18n/catalog.go");
const localizeGo = await read("internal/httpx/localize.go");
const configGo = await read("internal/config/config.go");
const responseGo = await read("internal/api/response.go");
const idempotencyGo = await read("internal/idempotency/middleware.go");
const appGo = await appSources();
const web = {
  packageJson: await read("web/package.json"),
  i18n: await read("web/src/i18n/index.js"),
  app: await read("web/src/App.vue"),
  main: await read("web/src/main.js"),
  request: await read("web/src/utils/request.js"),
  login: await read("web/src/views/Login.vue"),
  layout: await read("web/src/layouts/MainLayout.vue"),
  router: await read("web/src/router/index.js"),
  css: await read("web/src/assets/main.css"),
  vite: await read("web/vite.config.js"),
  env: await read("web/src/utils/env.js"),
  envCore: await read("web/src/utils/env-core.js"),
  mobileTest: await read("web/mobile_test.cjs")
};
const webSources = await collectWebSources("web");
const buildSh = await read("scripts/linux/secure-build.sh");
const verifySh = await read("scripts/linux/verify-artifacts.sh");
const archiveSh = await read("scripts/linux/archive-source.sh");
const makefile = await read("Makefile");
const workflow = await read(".github/workflows/quality.yml");

test("G7-01 多区域核心能力与配置段齐备", () => {
  for (const needle of ["ParseTag", "Negotiate", "ParseTimeZone", "Normalize", "ValidUTF8", "DefaultLanguage", "DefaultTimeZone"]) {
    assert.ok(i18nGo.includes(needle), `i18n 缺少 ${needle}`);
  }
  assert.match(i18nGo, /golang\.org\/x\/text\/language/, "BCP 47 必须使用标准库实现，禁止手写前缀匹配");
  assert.match(i18nGo, /unicode\/norm/, "必须提供 NFC 规范化能力");
  assert.match(configGo, /type I18nConf struct/);
  assert.match(configGo, /DefaultLanguage\s+string\s+`json:",default=zh-CN"`/);
  assert.match(configGo, /TimeZone\s+string\s+`json:",default=UTC"`/);
  assert.match(configGo, /func \(c \*Config\) EffectiveI18n\(\)/);
  assert.match(configGo, /i18n\.ParseTimeZone/, "时区必须按 IANA TZDB 校验，不能接受固定偏移量");
});

test("G7-02 前后端语言协商链路一致（响应头 + 请求头）", () => {
  assert.match(localizeGo, /ContentLanguageHeader/);
  assert.match(localizeGo, /AddVary\(w\.Header\(\), i18n\.AcceptLanguageValue\)/,
    "缺少 Vary: Accept-Language，缓存会把单一语言响应发给所有用户");
  assert.match(localizeGo, /i18n\.Negotiate\(/, "缺少 RFC 4647 lookup 协商");
  assert.match(localizeGo, /QueryParam|CookieName|HeaderOverride/, "缺少显式语言覆盖通道");
  assert.match(appGo, /server\.Use\(httpx\.LanguageMiddleware/, "语言中间件未接入应用装配");
  assert.match(responseGo, /httpx\.LocalizedMessage\(w, message\)/, "API 错误响应未接入本地化");
  assert.match(idempotencyGo, /httpx\.LocalizedMessage\(w, message\)/, "幂等中间件错误响应未接入本地化");
  assert.match(idempotencyGo, /ContentLanguageHeader/, "捕获型 ResponseWriter 必须传递语言头，否则契约不一致");
  // 前端必须与后端契约对齐：请求带当前语言，组件库文案随语言切换，启动时先协商。
  assert.match(web.request, /config\.headers\[LANGUAGE_HEADER\]\s*=\s*currentLanguage\.value/,
    "前端未携带 Accept-Language，后端错误提示将停留在默认语言");
  assert.match(web.request, /config\.headers\[LANGUAGE_OVERRIDE_HEADER\]\s*=\s*currentLanguage\.value/,
    "前端未携带 X-Aggrelay-Lang，显式语言选择不生效");
  assert.match(web.app, /<el-config-provider :locale="elementLocale">/, "Element Plus 组件库文案未随语言切换");
  assert.match(web.main, /initLanguage\(\)/, "挂载前未完成语言协商");
  assert.match(web.i18n, /LANGUAGE_STORAGE_KEY\s*=\s*'aggrelay_lang'/);
  assert.match(web.i18n, /LANGUAGE_QUERY_PARAM\s*=\s*'lang'/);
});

test("G7-03 内置英文目录覆盖全部存量错误文案", () => {
  const entries = [...catalogGo.matchAll(/^\s*"([^"]+)":\s*"([^"]*)",/gm)];
  assert.ok(entries.length >= 80, `英文目录条目过少: ${entries.length}`);
  const duplicates = new Set();
  for (const [, key, value] of entries) {
    assert.ok(/[\u4e00-\u9fff]/.test(key), `目录键应为中文源文案: ${key}`);
    assert.ok(!/[\u4e00-\u9fff]/.test(value), `译文不应残留中文: ${key} -> ${value}`);
    assert.ok(!duplicates.has(key), `重复目录键: ${key}`);
    duplicates.add(key);
  }
  for (const needle of ["内部错误", "未认证", "请求体不是合法 JSON"]) {
    assert.ok(duplicates.has(needle), `缺少高频文案译文: ${needle}`);
  }
});

test("G7-04 前端已并入、旧登录页移除、双语目录与布局适配齐备", async () => {
  // 前端源码必须在本仓库内，且不再保留被取代的单文件登录页。
  const pkg = JSON.parse(web.packageJson);
  assert.equal(pkg.name, "aggrelay-web", "前端包名与后端 JWTAudience 契约不一致");
  assert.ok(pkg.scripts?.["build:secure"], "缺少安全构建脚本 build:secure");
  assert.ok(await exists("web/src/views/Login.vue"), "缺少 Vue 登录页");
  assert.ok(await exists("web/scripts/obfuscate.mjs"), "缺少前端混淆脚本");
  assert.ok(!(await exists("deploy/web/index.html")), "旧单文件登录页仍存在，应由 Vue 前端取代");

  // 从源码文本提取消息目录（不依赖 node_modules），校验中英文键集完全一致。
  const literal = web.i18n.match(/const messages = (\{[\s\S]*?\n\})/);
  assert.ok(literal, "缺少内置消息目录");
  let catalog;
  assert.doesNotThrow(() => { catalog = Function(`return ${literal[1]}`)(); }, "消息目录无法解析");
  const langs = Object.keys(catalog);
  assert.ok(langs.includes("zh-CN") && langs.includes("en"), `必须内置中英文: ${langs}`);
  const base = Object.keys(catalog["zh-CN"]).sort();
  assert.ok(base.length >= 40, `目录键过少: ${base.length}`);
  for (const lang of langs) {
    assert.deepEqual(Object.keys(catalog[lang]).sort(), base, `${lang} 与 zh-CN 键集不一致`);
    assert.ok(["ltr", "rtl"].includes(catalog[lang].dir), `${lang} dir 非法`);
  }

  // 所有 t('key') 调用与路由 meta.title 语义键都必须在目录中登记，防止半翻译界面。
  const used = new Set();
  for (const source of [web.login, web.layout, web.app, web.main, web.request]) {
    for (const match of source.matchAll(/\bt\('([A-Za-z0-9_]+)'\)/g)) used.add(match[1]);
  }
  for (const match of web.router.matchAll(/title:\s*'([A-Za-z0-9_]+)'/g)) used.add(match[1]);
  for (const key of used) {
    assert.ok(base.includes(key), `前端引用了目录中不存在的 key: ${key}`);
  }

  // 扩展能力、BCP 47 规范化与文档属性同步。
  assert.match(web.i18n, /export function registerMessages\(/, "缺少第三语言扩展接入点");
  assert.match(web.i18n, /Intl\.getCanonicalLocales/, "语言标签必须规范化后再 lookup");
  assert.match(web.i18n, /document\.documentElement\.setAttribute\('lang'/);
  assert.match(web.i18n, /document\.documentElement\.setAttribute\('dir'/);
  assert.match(web.i18n, /localStorage/, "语言选择必须持久化");
  assert.ok(!/v-html/.test(web.login), "译文禁止用 v-html 注入，应使用模板插值");

  // 布局适配：长译文换行、窄屏堆叠、RTL 预留；API 目标不得写死部署域名。
  assert.match(web.login, /overflow-wrap:\s*anywhere/);
  assert.match(web.login, /@media \(max-width:\s*420px\)/);
  assert.match(web.login, /html\[dir="rtl"\]/);
  assert.match(web.css, /html\[dir="rtl"\]/);
  assert.match(web.vite, /VITE_API_TARGET/, "API 代理目标必须可配置");
  assert.match(web.env, /VITE_PROD_HOSTS/, "正式环境域名必须可配置");
  assert.match(web.mobileTest, /AGGRELAY_TEST_PASSWORD/, "测试账号口令必须由环境变量注入");

  // 全前端源码不得内置真实凭据或某个部署环境的域名/IP，避免派生平台时泄漏。
  assert.ok(webSources.length >= 20, `前端源码文件过少: ${webSources.length}`);
  for (const relative of webSources) {
    const source = await read(relative);
    assert.ok(!/qQ0aZorkFaYCfYiNTSiS/.test(source), `${relative} 内置明文口令`);
    assert.ok(!/yh-ad\.com|43\.159\.228\.15/.test(source), `${relative} 写死部署域名或 IP`);
  }
  // 登录用例不得依赖中文 placeholder，否则切换语言后自动化必然失效。
  assert.match(web.mobileTest, /input\[autocomplete="username"\]/);
});

test("G7-05 加固编译参数完整且不含已知破坏性选项", () => {
  for (const needle of ["-trimpath", "-buildvcs=false", "-s -w -buildid=", "sha256sum", "version -m", "mod verify", "SBOM.json", "BUILD-INFO.txt"]) {
    assert.ok(buildSh.includes(needle), `secure-build.sh 缺少 ${needle}`);
  }
  assert.match(buildSh, /CGO_ENABLED=0/);
  assert.match(buildSh, /SOURCE_DATE_EPOCH/);
  assert.match(buildSh, /GOGARBLE/, "混淆范围必须限定为项目自身包");
  assert.ok(!/garble[^\n]*-literals/.test(buildSh),
    "禁止 -literals：会破坏 go-zero 的 json tag 解析");
  for (const script of [buildSh, verifySh, archiveSh]) {
    assert.ok(!/GOSUMDB=off/.test(script), "禁止关闭模块校验数据库");
    assert.ok(!/rm\s+-rf/.test(script), "加固脚本禁止自动化递归删除");
    assert.match(script, /set -euo pipefail/);
  }
  assert.match(archiveSh, /pbkdf2/);
  assert.match(archiveSh, /未删除任何明文源码/, "必须明确声明不自动删除明文");
});

test("G7-06 部署前完整性校验覆盖七类断言", () => {
  for (const needle of ["sha256sum -c SHA256SUMS", "no symbols", "源码路径", "SBOM.json", "BUILD-INFO.txt", "权限", "go version -m"]) {
    assert.ok(verifySh.includes(needle), `verify-artifacts.sh 缺少 ${needle}`);
  }
  assert.match(verifySh, /exit 1/, "校验失败必须 fail closed");
});

test("G7-07 构建、CI 与规范文档已接入", () => {
  for (const target of ["verify-deps", "secure-build", "verify-artifacts", "gates"]) {
    assert.match(makefile, new RegExp(`^${target}:`, "m"), `Makefile 缺少 ${target}`);
  }
  assert.match(workflow, /go mod verify/);
  assert.match(workflow, /go mod tidy -diff/);
  assert.match(workflow, /i18n-security\.test\.mjs/);
});

test("G7-09 测试环境徽标仅在本机 Windows 且无域名时显示", () => {
  // 结构约束：判定落在可被 Node 真实执行的内核里，旧「未配置即全站测试环境」不得回归。
  assert.match(web.envCore, /export function shouldShowTestBadge\(/, "缺少独立判定内核");
  assert.match(web.env, /shouldShowTestBadge/, "env.js 必须调用判定内核");
  assert.match(web.env, /VITE_PROD_HOSTS/, "正式环境域名必须可配置");
  assert.ok(!/未配置时所有访问都视为测试环境/.test(web.env),
    "禁止回归为「未配置构建变量即全站显示测试环境」");
  assert.match(web.login, /v-if="isTest"/, "登录页徽标必须受判定控制");
  assert.match(web.layout, /v-if="isTest"/, "顶栏徽标必须受判定控制");

  const win = {
    platform: "Win32",
    userAgentDataPlatform: "Windows",
    userAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120 Safari/537.36"
  };
  const linux = {
    platform: "Linux x86_64",
    userAgentDataPlatform: "Linux",
    userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/120 Safari/537.36"
  };
  // Windows 主机上的移动端仿真：platform 仍是 Win32，但 UA 明确为 iPhone，必须判否。
  const ios = {
    platform: "Win32",
    userAgentDataPlatform: "Windows",
    userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Version/17.0 Mobile Safari/604.1"
  };

  const cases = [
    ["Windows + localhost", { ...win, hostname: "localhost" }, true],
    ["Windows + 127.0.0.1", { ...win, hostname: "127.0.0.1" }, true],
    ["Windows + 127.10.2.3", { ...win, hostname: "127.10.2.3" }, true],
    ["Windows + [::1]:5173", { ...win, hostname: "[::1]:5173" }, true],
    ["Windows + 0.0.0.0", { ...win, hostname: "0.0.0.0" }, true],
    ["Windows + 正式域名", { ...win, hostname: "example.com" }, false],
    ["Windows + 公网 IP（文档保留地址）", { ...win, hostname: "203.0.113.10" }, false],
    ["Windows + 内网 IP", { ...win, hostname: "192.168.1.10" }, false],
    ["Windows + 带点本机别名", { ...win, hostname: "app.localhost" }, false],
    ["Linux + localhost", { ...linux, hostname: "localhost" }, false],
    ["iPhone 仿真 + localhost", { ...ios, hostname: "localhost" }, false],
    ["SSR / 非浏览器", { ...win, hostname: "localhost", available: false }, false],
    ["本机但无可观测平台信息", { hostname: "localhost", userAgent: "" }, false],
    ["VITE_PROD_HOSTS 命中本机", { ...win, hostname: "localhost", prodHosts: "localhost,example.com" }, false],
    ["VITE_PROD_HOSTS 逗号串不误伤", { ...win, hostname: "127.0.0.1", prodHosts: ["example.com"] }, true]
  ];
  for (const [label, context, expected] of cases) {
    assert.equal(shouldShowTestBadge(context), expected, `判定矩阵失败: ${label}`);
  }

  // 原子能力：host 归一化、严格回环白名单、平台识别，防止后续放宽为「任意 IP」。
  assert.equal(normalizeHost("[::1]:5173"), "::1");
  assert.equal(normalizeHost("LOCALHOST."), "localhost");
  assert.equal(isLocalLoopbackHost("203.0.113.10"), false);
  assert.equal(isLocalLoopbackHost("example.com"), false);
  assert.equal(isLocalLoopbackHost("localhost"), true);
  assert.equal(isWindowsClient(win), true);
  assert.equal(isWindowsClient(ios), false);
  assert.equal(isWindowsClient(linux), false);
});

test("G7-08 规范与评估报告存在", async () => {
  assert.ok(await exists("docs/standards/多区域适配规范.md"), "缺少多区域适配规范");
  assert.ok(await exists("docs/standards/部署安全与代码保护规范.md"), "缺少部署安全规范");
  assert.ok(await exists("docs/reports/verification/20261206-多区域与安全加固及遗留项全量评估.md"), "缺少遗留项评估报告");
  const gates = await read("docs/standards/阶段门禁.md");
  assert.match(gates, /G7/, "阶段门禁规范未登记 G7");
  const index = await read("docs/README.md");
  assert.match(index, /多区域适配规范/);
  assert.match(index, /部署安全与代码保护规范/);
});
