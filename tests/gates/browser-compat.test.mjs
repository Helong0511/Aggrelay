// G11 跨浏览器 / 移动端运行时兼容门禁。
// 针对 Chromium 控制台两类典型「非应用故障」：权限策略 unload 违规（浏览器诊断）
// 与扩展消息通道提前关闭（chrome.runtime 异步响应丢失）。
// 本门禁静态锁死「项目自身不依赖 unload、扩展噪声不与业务错误混流、移动端视口与安全区、
// 服务端策略显式声明」，并对无框架依赖的运行时守卫做真实 Node 单元测试。
// 边界：不打开浏览器，不安装/禁用扩展，不证明真机渲染效果。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  isExternalRuntimeError,
  isExtensionSource,
  onPageHide,
  onVisibilityHidden,
  LIFECYCLE_EVENTS,
  beacon
} from "../../web/src/utils/runtime-guard.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

async function collectSources(directory) {
  const entries = await readdir(path.join(root, directory), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const relative = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (["node_modules", "dist", "shots"].includes(entry.name)) continue;
      files.push(...await collectSources(relative));
    } else if (/\.(?:js|cjs|mjs|vue)$/.test(entry.name)) {
      files.push(relative);
    }
  }
  return files;
}

const sources = await collectSources("web/src");
const guard = await read("web/src/utils/runtime-guard.js");
const main = await read("web/src/main.js");
const html = await read("web/index.html");
const css = await read("web/src/assets/main.css");
const nginx = await read("deploy/nginx/aggrelay-tls.conf.template");
const httpx = await read("internal/httpx/httpx.go");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");

test("G11-01 全站禁止依赖 unload / beforeunload（bfcache 与移动端不可靠）", async () => {
  assert.ok(sources.length >= 15, `前端源码文件过少: ${sources.length}`);
  // 只匹配「实际注册监听器」的写法，注释里讨论 unload 是允许的。
  const forbidden = [
    /(?:addEventListener|removeEventListener)\(\s*['"`](?:unload|beforeunload)['"`]/,
    /\.on(?:before)?unload\s*=/,
    /window\.on(?:before)?unload\s*=/
  ];
  const violations = [];
  for (const relative of sources) {
    const text = await read(relative);
    for (const [i, line] of text.split("\n").entries()) {
      const stripped = line.trimStart();
      if (stripped.startsWith("//") || stripped.startsWith("*") || stripped.startsWith("/*")) continue;
      if (forbidden.some((pattern) => pattern.test(line))) violations.push(`${relative}:${i + 1} ${stripped}`);
    }
  }
  assert.deepEqual(violations, [], `发现依赖 unload 的代码:\n${violations.join("\n")}`);
});

test("G11-02 生命周期封装只用标准事件，且不调用浏览器专有 API", () => {
  assert.equal(LIFECYCLE_EVENTS.hide, "pagehide");
  assert.equal(LIFECYCLE_EVENTS.show, "pageshow");
  assert.equal(LIFECYCLE_EVENTS.visibility, "visibilitychange");
  assert.equal(LIFECYCLE_EVENTS.freeze, "freeze");
  assert.equal(LIFECYCLE_EVENTS.resume, "resume");
  assert.match(guard, /export function onPageHide\(/);
  assert.match(guard, /export function onVisibilityHidden\(/);
  assert.match(guard, /export function beacon\(/);
  assert.match(guard, /event\.persisted/, "pagehide 必须区分 bfcache 持久化");
  assert.ok(!/\b(?:chrome|browser)\.runtime\.\w+\s*\(/.test(guard),
    "守卫不得调用扩展专有 API，否则会在 Firefox / Safari / 移动端直接抛错");
  assert.ok(!/addEventListener\(['"`](?:unload|beforeunload)['"`]/.test(guard));
});

test("G11-03 全局错误通道隔离扩展噪声，业务错误仍原样上报", () => {
  assert.match(main, /import \{[^}]*isExternalRuntimeError[^}]*\} from '\.\/utils\/runtime-guard'/);
  assert.match(main, /isExternalRuntimeError\(\{/);
  assert.match(main, /isExtensionSource\(event\.filename/);
  assert.match(main, /logger\.debug\('external-runtime'/);
  assert.match(main, /logger\.error\('unhandled-rejection'/);
  assert.match(main, /logger\.fatal\('runtime-error'/);
  assert.match(main, /event\.preventDefault\(\)/, "确证为扩展噪声时需阻止 Uncaught (in promise) 打印");
  // 外部分支不得升级为 ERROR/FATAL，否则远程告警会被扩展刷屏。
  const externalBranch = main.slice(main.indexOf("isExternalRuntimeError({"), main.indexOf("logger.error('unhandled-rejection'"));
  assert.ok(!/logger\.(error|fatal)\(/.test(externalBranch), "扩展噪声不得进入 ERROR/FATAL");
});

test("G11-04 移动端视口、安全区与字号稳定", () => {
  assert.match(html, /viewport-fit=cover/, "iOS 刘海屏需要 viewport-fit=cover");
  assert.match(html, /name="color-scheme" content="light"/, "需锁定浅色配色，避免深色模式反色");
  assert.match(html, /width=device-width, initial-scale=1\.0/);
  assert.match(css, /env\(safe-area-inset-left\)/);
  assert.match(css, /env\(safe-area-inset-right\)/);
  assert.match(css, /env\(safe-area-inset-bottom\)/);
  assert.match(css, /-webkit-text-size-adjust:\s*100%/);
  assert.match(css, /@media \(max-width: 768px\)/);
  assert.match(css, /@media \(max-width: 420px\)/);
});

test("G11-05 静态资源与 API 的 Permissions-Policy 逐字一致且显式禁用 unload", () => {
  const nginxHit = nginx.match(/add_header\s+Permissions-Policy\s+"([^"]+)"/);
  const goHit = httpx.match(/const\s+permissionsPolicy\s*=\s*"([^"]+)"/);
  assert.ok(nginxHit, "Nginx 模板缺少 Permissions-Policy");
  assert.ok(goHit, "Go SecurityHeaders 缺少 permissionsPolicy 常量");
  assert.equal(nginxHit[1], goHit[1], "两层入口策略不一致");
  assert.match(nginxHit[1], /(?:^|,\s*)unload=\(\)/);
  assert.match(goHit[1], /geolocation=\(\)/);
  assert.match(httpx, /header\.Set\("Permissions-Policy", permissionsPolicy\)/);
  assert.match(nginx, /不能消除已安装的浏览器扩展/, "文档必须说明该头不能消除扩展噪声");
});

test("G11-06 运行时分类与生命周期回调真实执行（纯 Node，无 DOM）", () => {
  // 截图中的两条真实错误形态。
  assert.equal(isExternalRuntimeError({
    message: "A listener indicated an asynchronous response by returning true, but the message channel closed before a response was received",
    filename: "dashboard:1"
  }), true, "扩展消息通道错误必须归类为外部噪声");
  assert.equal(isExternalRuntimeError({
    message: "[Violation] Permissions policy violation: unload is not allowed in this document.",
    filename: "injected.js:1"
  }), true);
  assert.equal(isExtensionSource("injected.js:1"), true);
  assert.equal(isExtensionSource("chrome-extension://abcdef/injected.js:1"), true);
  assert.equal(isExtensionSource("moz-extension://xyz/content_script_bundle.js:108"), true);
  // 反例：真实业务错误、未知来源、空值一律按业务错误处理，禁止误杀。
  assert.equal(isExternalRuntimeError({ message: "TypeError: Cannot read properties of undefined", filename: "/assets/index-abc.js" }), false);
  assert.equal(isExternalRuntimeError({ message: "Request failed with status code 500", filename: "dashboard:1" }), false);
  assert.equal(isExternalRuntimeError({}), false);
  assert.equal(isExternalRuntimeError(null), false);

  // fake window/document 验证注册、persisted 传递与注销。
  const registry = new Map();
  const win = {
    addEventListener: (name, fn) => registry.set(name, fn),
    removeEventListener: (name) => registry.delete(name)
  };
  const hiddenEvents = [];
  const offHide = onPageHide((payload) => hiddenEvents.push(payload), win);
  assert.ok(registry.has("pagehide"));
  registry.get("pagehide")({ persisted: true });
  registry.get("pagehide")({ persisted: false });
  assert.deepEqual(hiddenEvents.map((e) => e.persisted), [true, false]);
  offHide();
  assert.ok(!registry.has("pagehide"));

  const docRegistry = new Map();
  const doc = {
    visibilityState: "visible",
    addEventListener: (name, fn) => docRegistry.set(name, fn),
    removeEventListener: (name) => docRegistry.delete(name)
  };
  let hiddenCount = 0;
  const offVisibility = onVisibilityHidden(() => hiddenCount++, doc);
  assert.ok(docRegistry.has("visibilitychange"));
  docRegistry.get("visibilitychange")();
  assert.equal(hiddenCount, 0, "visible 状态不应触发 hidden 回调");
  doc.visibilityState = "hidden";
  docRegistry.get("visibilitychange")();
  assert.equal(hiddenCount, 1);
  offVisibility();
  assert.ok(!docRegistry.has("visibilitychange"));

  // 非浏览器环境必须安全降级为空操作，而不是抛异常。
  assert.doesNotThrow(() => onPageHide(() => {}, null)());
  assert.equal(typeof beacon("/api/telemetry", "x"), "boolean");
});

test("G11-07 兼容矩阵文档、CI 与门禁规范已接入", async () => {
  const spec = await read("docs/standards/跨浏览器与移动端兼容规范.md");
  for (const name of ["Chromium", "Firefox", "Safari", "iOS", "Android", "WebView", "无痕模式", "bfcache", "injected.js"]) {
    assert.ok(spec.includes(name), `兼容规范缺少 ${name} 的说明`);
  }
  assert.match(spec, /Permissions policy violation/);
  assert.match(spec, /A listener indicated an asynchronous response/);
  assert.match(workflow, /browser-compat\.test\.mjs/, "CI 未运行 G11");
  assert.match(gatesDoc, /## G11/, "阶段门禁规范未登记 G11");
  assert.ok(await exists("web/src/utils/runtime-guard.js"));
});
