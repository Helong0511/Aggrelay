// 命名、包文档与行为约束门禁：把审核规范固化为可执行断言，覆盖存量并防止回归。
// 2026-12-29 全维度审核后新增，对应 CRT-01/02/04/05 与 GEN-01/02/04/05/06/08/11/12/13。
import test from "node:test";
import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

async function walk(rel, ext) {
  const out = [];
  for (const entry of await readdir(path.join(root, rel), { withFileTypes: true })) {
    const next = `${rel}/${entry.name}`;
    if (entry.isDirectory()) {
      if (entry.name !== "node_modules" && entry.name !== "dist") out.push(...await walk(next, ext));
    } else if (entry.name.endsWith(ext)) {
      out.push(next);
    }
  }
  return out.sort();
}

const goFiles = (await walk("internal", ".go")).concat(await walk("cmd", ".go"));
const goProd = goFiles.filter((f) => !f.endsWith("_test.go"));
const goText = new Map(await Promise.all(goProd.map(async (f) => [f, await read(f)])));

test("N-01 每个内部库包有且仅有一处包注释，禁止中文所有格", async () => {
  const counts = new Map();
  for (const [f, text] of goText) {
    if (!f.startsWith("internal/")) continue;
    const dir = path.dirname(f);
    counts.set(dir, (counts.get(dir) || 0) + text.split("\n").filter((l) => l.startsWith("// Package ")).length);
    assert.doesNotMatch(text, /^\/\/ Package [A-Za-z0-9_]+ 的/m,
      `${f} 使用中文所有格包注释，违反《命名与注释规范》§5.2`);
  }
  assert.ok(counts.size >= 40, "包覆盖面异常");
  for (const [dir, n] of counts) {
    assert.equal(n, 1, `${dir} 包注释数量 = ${n}，必须恰好为 1（go doc 只接受唯一权威包文档）`);
  }
});

test("N-02 导出声明具备以名称开头的文档注释（重点回归项）", async () => {
  const required = [
    ["internal/api/resource_schedule.go", "func NewResourceScheduleHandler("],
    ["internal/httpx/strictjson.go", "func DecodeStrict("],
    ["internal/resload/engine.go", "func NewEngine("],
    ["internal/resload/policy.go", "func DefaultBounds("],
    ["internal/resload/policy.go", "func BaselineAllocation("],
    ["internal/resload/store.go", "type Store struct"],
    ["internal/resload/store.go", "func NewStore("],
    ["internal/resload/traffic.go", "func NewTraffic("],
    ["internal/userlife/guards.go", "func NewLastAdminGuard("],
  ];
  for (const [f, sig] of required) {
    const lines = goText.get(f).split("\n");
    const i = lines.findIndex((l) => l.startsWith(sig));
    assert.ok(i > 0, `${f} 缺少 ${sig}`);
    assert.match(lines[i - 1], /^\/\/ /, `${f} 导出声明 ${sig} 缺少文档注释`);
  }
});

test("N-03 缩写表：禁止 openApi（应为 openAPI）", async () => {
  for (const [f, text] of goText) {
    assert.doesNotMatch(text, /\bopenApi\b/, `${f} 违反缩写表 N-03`);
  }
  for (const f of ["web/src/config/navigation.js", "web/src/i18n/index.js",
    "internal/modules/builtin/contributors.go"]) {
    assert.doesNotMatch(goText.get(f) ?? await read(f), /\bopenApi\b/, `${f} 违反缩写表 N-03`);
  }
});

test("D-V 开放 API 处理器必须使用 DecodeStrict 且存在严格解析行为测试", async () => {
  const openapi = goText.get("internal/api/openapi_endpoints.go");
  const handlers = openapi.match(/func \w+OpenHandler\(/g) || [];
  assert.ok(handlers.length >= 3, "开放 API 处理器数量异常");
  // 含请求体的回显处理器必须严格解码。
  const echoBody = openapi.slice(openapi.indexOf("func EchoOpenHandler("));
  assert.match(echoBody.slice(0, echoBody.indexOf("\n}")), /httpx\.DecodeStrict\(/);
  assert.match(echoBody.slice(0, echoBody.indexOf("\n}")), /maxEchoResponseBytes/);
  const test = await read("internal/api/openapi_endpoints_test.go");
  assert.match(test, /TestEchoOpenHandlerStrictParsing/);
  assert.match(test, /TestEchoOpenHandlerResponseAmplificationLimit/);
});

test("D-T authz 生产代码不得重置为 context.Background()", () => {
  for (const [f, text] of goText) {
    if (!f.startsWith("internal/authz/")) continue;
    assert.doesNotMatch(text, /context\.Background\(\)/, `${f} 重置了请求/同步链路上下文`);
  }
  assert.match(goText.get("internal/authz/adapter.go"), /NewSQLAdapter\(ctx context\.Context/);
  assert.match(goText.get("internal/authz/authz.go"), /func \(a \*Enforcer\) Reload\(ctx context\.Context\)/);
});

test("M-01 函数长度棘轮：生产 Go 函数不得超过 150 行", () => {
  // 2026-12-29 拆分 New(490)、buildRoutes(287)、Login(182)、PutPart(169) 后收紧至 150。
  for (const [f, text] of goText) {
    const lines = text.split("\n");
    for (let i = 0; i < lines.length; i++) {
      if (!lines[i].startsWith("func ")) continue;
      let depth = 0;
      for (let j = i; j < lines.length; j++) {
        depth += (lines[j].match(/\{/g) || []).length - (lines[j].match(/\}/g) || []).length;
        if (depth === 0 && j > i) {
          assert.ok(j - i + 1 <= 150, `${f}:${i + 1} 函数 ${lines[i].slice(0, 60)} 达 ${j - i + 1} 行，超过 150 行上限`);
          break;
        }
      }
    }
  }
});

test("M-02 审计收尾超时统一收敛到 DetachedAuditContext", () => {
  let count = 0;
  for (const [f, text] of goText) {
    assert.doesNotMatch(text, /httpx\.DetachedContext\(r, 2\*time\.Second\)/,
      `${f} 仍硬编码 2s 审计超时，应改用 DetachedAuditContext`);
    count += (text.match(/httpx\.DetachedAuditContext\(r\)/g) || []).length;
  }
  assert.ok(count >= 20, `审计超时收敛点不足：${count}`);
  assert.match(goText.get("internal/httpx/context.go"), /func DetachedAuditContext\(/);
});

test("M-03 导出包级配置表不得暴露可变 map/slice 引用", () => {
  for (const [f, text] of goText) {
    assert.doesNotMatch(text, /^var [A-Z][A-Za-z0-9_]* = (?:map\[|\[\]|\*?\[\])/m,
      `${f} 暴露了可写的导出包级 map/slice，应改为返回副本的函数`);
  }
  assert.match(goText.get("internal/userx/store.go"), /func SubjectTypes\(\) \[\]SubjectType/);
  assert.match(goText.get("internal/userx/store.go"), /func PlatformRoles\(\) \[\]string/);
  assert.match(goText.get("internal/platform/versioncheck/check.go"), /func RequiredV2Migrations\(\) \[\]string/);
});

test("P-01 让行路径复用 timer，i18n 目录注册 fail-fast", () => {
  assert.doesNotMatch(goText.get("internal/resload/admit.go"), /time\.After\(/);
  assert.match(goText.get("internal/resload/admit.go"), /timer\.Reset\(/);
  assert.doesNotMatch(goText.get("internal/i18n/i18n.go"), /_ = c\.Register\(/);
});

test("FE-01 前端无空 catch，幂等键优先密码学随机", async () => {
  const feFiles = await walk("web/src", ".vue");
  feFiles.push(...await walk("web/src", ".js"));
  for (const f of feFiles) {
    assert.doesNotMatch(await read(f), /catch\s*\{\s*\}/, `${f} 存在静默空 catch`);
  }
  const req = await read("web/src/utils/request.js");
  assert.match(req, /crypto\.randomUUID\(\)/);
});
