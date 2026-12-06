// G8 前端全站国际化与布局适配门禁。
// 两类断言：① 静态扫描——所有 UI 中文文案必须经 t()/$t() 引用，目录必须完整覆盖；
//           ② 真实运行时——直接 import 无框架依赖的查找内核，验证恒等回退、译文、
//              占位符替换、目录校验与 RTL 伪语言扩展（不依赖 node_modules）。
// 边界：本门禁不打开浏览器，不证明真实桌面/移动/RTL 渲染效果。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { lookupText, validateCatalog, placeholders, catalogKeySet } from "../../web/src/i18n/core.js";
import { TEXT_CATALOG } from "../../web/src/i18n/text-catalog.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

/** 收集前端源码；i18n/ 是目录数据源（中文键与中文译文），不参与「必须经 t()」检查。 */
async function collectSources(directory) {
  const entries = await readdir(path.join(root, directory), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const relative = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (["node_modules", "dist", "shots", "i18n"].includes(entry.name)) continue;
      files.push(...await collectSources(relative));
    } else if (/\.(?:js|cjs|mjs|vue)$/.test(entry.name)) {
      files.push(relative);
    }
  }
  return files;
}

const sources = await collectSources("web/src");
const catalogSource = await read("web/src/i18n/text-catalog.js");
const indexSource = await read("web/src/i18n/index.js");
const coreSource = await read("web/src/i18n/core.js");
const css = await read("web/src/assets/main.css");
const login = await read("web/src/views/Login.vue");
const app = await read("web/src/App.vue");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");

const ZH = /[\u4e00-\u9fff]/;
const QUOTED = /(['"`])((?:(?!\1)[^\n])*?)\1/g;
const T_ARG = /(?:\$?t)\(\s*(['"`])((?:(?!\1)[^\n])*?)\1/g;
const USED_KEYS = /(?:\$?t)\(\s*(['"])([^'"\n]*[\u4e00-\u9fff][^'"\n]*)\1/g;

test("G8-01 全站 UI 中文文案必须经 t()/$t() 引用（注释与目录数据源豁免）", async () => {
  assert.ok(sources.length >= 15, `前端源码文件过少: ${sources.length}`);
  const violations = [];
  for (const relative of sources) {
    const text = await read(relative);
    for (const [offset, line] of linesWithOffset(text)) {
      const stripped = line.trimStart();
      if (stripped.startsWith("//") || stripped.startsWith("*") || stripped.startsWith("/*") || stripped.startsWith("<!--")) continue;
      // t()/$t() 的第一个字符串参数区间：其中的中文是合法的译文键。
      const allowed = [];
      for (const m of line.matchAll(T_ARG)) {
        allowed.push([m.index + m[0].indexOf(m[1]), m.index + m[0].indexOf(m[1]) + m[1].length + m[2].length]);
      }
      for (const m of line.matchAll(QUOTED)) {
        if (!ZH.test(m[2])) continue;
        const start = m.index;
        const end = start + m[0].length;
        // 两种合法形态：中文字符串本身就是 t() 的第一个参数；或外层是 HTML 属性
        // （如 :label="$t('文件名')"），其引号区间完整包住了内部的 t() 调用。
        const covered = allowed.some(([a, b]) =>
          (start >= a && start < b) || (start <= a && b <= end)
        );
        if (!covered) violations.push(`${relative}:${offset} ${m[2].slice(0, 40)}`);
      }
    }
  }
  assert.deepEqual(violations, [], `发现未经 t() 的硬编码中文文案:\n${violations.join("\n")}`);
});

/** 返回 [行号, 行内容]，避免 splitlines 丢失行号。 */
function linesWithOffset(text) {
  return text.split("\n").map((line, i) => [i + 1, line]);
}

test("G8-02 业务文案目录完整覆盖所有中文键引用", async () => {
  const catalogKeys = new Set(Object.keys(TEXT_CATALOG.en));
  assert.ok(catalogKeys.size >= 250, `业务目录键过少: ${catalogKeys.size}`);
  const referenced = new Set();
  for (const relative of sources) {
    const text = await read(relative);
    for (const m of text.matchAll(USED_KEYS)) referenced.add(m[2]);
  }
  assert.ok(referenced.size >= 200, `源码引用的中文键过少: ${referenced.size}`);
  for (const key of referenced) {
    assert.ok(catalogKeys.has(key), `目录缺少译文键: ${key}`);
  }
});

test("G8-03 英文译文质量：无中文残留、非空、已翻译、占位符一致", () => {
  for (const [key, value] of Object.entries(TEXT_CATALOG.en)) {
    assert.equal(typeof value, "string", `${key} 译文不是字符串`);
    assert.ok(value.trim().length > 0, `${key} 译文为空`);
    assert.ok(!ZH.test(value), `${key} 译文残留中文: ${value}`);
    assert.notEqual(value, key, `${key} 未翻译`);
    assert.deepEqual(placeholders(value).sort(), placeholders(key).sort(), `${key} 占位符集合不一致`);
  }
  // 语义键目录与业务键目录不得重叠，否则查找顺序会产生歧义。
  const literal = indexSource.match(/const messages = (\{[\s\S]*?\n\})/);
  assert.ok(literal, "缺少语义键目录");
  const semantic = Function(`return ${literal[1]}`)();
  const semanticKeys = Object.keys(semantic["zh-CN"]);
  for (const key of Object.keys(TEXT_CATALOG.en)) {
    assert.ok(!semanticKeys.includes(key), `键空间冲突: ${key}`);
  }
  for (const lang of Object.keys(semantic)) {
    assert.deepEqual(Object.keys(semantic[lang]).sort(), semanticKeys.sort(), `${lang} 语义键集不一致`);
  }
});

test("G8-04 运行时查找内核：恒等回退 / 译文 / 占位符 / fallback / 语义键优先", () => {
  const messages = { "zh-CN": { loginTitle: "Aggrelay 管理后台" }, en: { loginTitle: "Aggrelay Console" } };
  assert.equal(lookupText(messages, TEXT_CATALOG, "zh-CN", "zh-CN", "创建时间"), "创建时间",
    "默认语言必须恒等回退，保证迁移前行为逐字一致");
  assert.equal(lookupText(messages, TEXT_CATALOG, "en", "zh-CN", "创建时间"), "Created at");
  assert.equal(lookupText(messages, TEXT_CATALOG, "en", "zh-CN", "loginTitle"), "Aggrelay Console",
    "语义键必须优先于业务目录");
  assert.equal(lookupText(messages, TEXT_CATALOG, "en", "zh-CN", "「{p0}」上传成功", { p0: "a.txt" }),
    '"a.txt" uploaded successfully');
  assert.equal(lookupText(messages, TEXT_CATALOG, "zh-CN", "zh-CN", "「{p0}」上传成功", { p0: "a.txt" }),
    "「a.txt」上传成功", "中文环境占位符也必须正确回填");
  assert.equal(lookupText(messages, TEXT_CATALOG, "en", "zh-CN", "未登记键", "compat fallback"), "compat fallback");
  assert.equal(lookupText(messages, TEXT_CATALOG, "ja-JP", "zh-CN", "创建时间"), "创建时间",
    "未登记语言必须安全回退到默认语言");
});

test("G8-05 第三语言 / RTL 伪语言扩展：键集校验与运行时切换", () => {
  assert.match(indexSource, /export function registerTextMessages\(/);
  assert.match(indexSource, /validateCatalog\(TEXT_CATALOG\.en, table\)/);
  assert.match(indexSource, /export function registerMessages\(/);
  assert.match(coreSource, /export function validateCatalog\(/);

  const base = TEXT_CATALOG.en;
  assert.ok(validateCatalog(base, TEXT_CATALOG.en), "英文目录应通过自身校验");
  // 构造 RTL 伪语言：译文加标记但仍保留全部占位符。
  const pseudo = Object.fromEntries(Object.entries(base).map(([k, v]) => [k, `‮[RTL] ${v}`]));
  assert.ok(validateCatalog(base, pseudo), "合法伪语言目录应被接受");
  assert.equal(lookupText({}, { pseudo }, "pseudo", "zh-CN", "创建时间"), "‮[RTL] Created at");

  assert.equal(validateCatalog(base, {}), false, "键集不一致必须拒绝");
  const missing = { ...base };
  delete missing["创建时间"];
  assert.equal(validateCatalog(base, missing), false, "缺键必须拒绝");
  const untranslated = { ...base, 创建时间: "创建时间" };
  assert.equal(validateCatalog(base, untranslated), false, "未翻译必须拒绝");
  const broken = { ...base, "「{p0}」上传成功": "uploaded" };
  assert.equal(validateCatalog(base, broken), false, "占位符丢失必须拒绝");
  // 日语等语言合法包含汉字，不得因 CJK 字符被误拒。
  const japanese = Object.fromEntries(Object.entries(base).map(([k, v]) => [k, `訳:${v}`]));
  assert.ok(validateCatalog(base, japanese));
  assert.equal(typeof catalogKeySet(base), "string");
});

test("G8-06 布局适配：RTL 样式、窄屏媒体查询、组件库语言联动", () => {
  assert.match(css, /html\[dir="rtl"\]/, "缺少全局 RTL 样式");
  assert.match(login, /overflow-wrap:\s*anywhere/, "长译文必须允许换行");
  assert.match(login, /@media \(max-width:\s*420px\)/, "缺少窄屏布局");
  assert.match(login, /html\[dir="rtl"\]/, "登录页缺少 RTL 适配");
  assert.match(app, /<el-config-provider :locale="elementLocale">/, "组件库文案未随语言切换");
  assert.match(indexSource, /document\.documentElement\.setAttribute\('dir'/, "未把 dir 写入文档");
  assert.match(css, /@media/, "缺少响应式媒体查询");
});

test("G8-07 门禁与 CI 已接入 G8，且延迟求值约定已落地", async () => {
  assert.match(workflow, /i18n-full\.test\.mjs/, "CI 未运行 G8");
  assert.match(gatesDoc, /G8/, "阶段门禁规范未登记 G8");
  assert.ok(await exists("web/src/i18n/core.js"), "缺少框架无关查找内核");
  assert.ok(await exists("web/src/i18n/text-catalog.js"), "缺少业务文案目录");
  // 模块顶层常量若在加载时求值，语言切换后会停留在旧语言：必须改为延迟求值函数。
  const apiHelper = await read("web/src/utils/api-helper.js");
  const datetime = await read("web/src/utils/datetime.js");
  const mainLayout = await read("web/src/layouts/MainLayout.vue");
  assert.match(apiHelper, /\(\) => t\('网络连接失败，请检查网络'\)/, "默认提示必须延迟求值");
  assert.match(apiHelper, /DEFAULT_MESSAGES\.unknown\(\)/, "调用处必须求值函数");
  assert.match(datetime, /label: \(\) => t\('中国标准时间 \(UTC\+8\)'\)/, "时区标签必须延迟求值");
  assert.match(mainLayout, /tz\.label\(\)/, "时区下拉必须调用函数");
  assert.match(catalogSource, /TEXT_CATALOG_KEYS/, "目录必须导出键集供诊断");
  // useList.js 的调试日志保持语言无关，避免与 t 命名冲突。
  const useList = await read("web/src/composables/useList.js");
  assert.ok(!/第\$\{page\.value\}页/.test(useList), "调试日志不应包含中文 UI 文案");
  assert.match(useList, /totalCount/, "局部变量不得与 i18n 的 t 冲突");
});
