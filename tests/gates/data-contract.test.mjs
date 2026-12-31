import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const specPath = path.join(root, "docs/api/openapi.json");
const standardPath = path.join(root, "docs/standards/数据交互与验证规范.md");
const reportPath = path.join(root, "docs/reports/verification/20261206-数据交互标准化符合性评估.md");

const spec = JSON.parse(await readFile(specPath, "utf8"));
const standard = await readFile(standardPath, "utf8");

// 棘轮基线：只允许变好，不允许回退。变更必须同步修改规范第 8 节并登记原因。
// backgroundTimeout 由 27 收紧到 4：请求链路内 22 处已改用 httpx.DetachedContext /
// DetachedFrom（context.WithoutCancel 保留 RequestID / trace 值）。剩余 4 处为
// 启动探活、优雅关闭与幂等写回等无请求作用域的生命周期上下文，属有意保留。
const baseline = {
  backgroundTimeout: 4,
  maxBytesReader: 12,
  strictDecoder: 1
};

// 与 tests/gates/openapi.test.mjs 保持一致的公开入口白名单。
// mfa/challenge 在认证之前调用，无法使用租户级幂等键作用域；其去重由签名票据的
// 5 分钟 TTL 与一次性 jti 消费承担（见 internal/userx/totp.go 与 store.go）。
const idempotencyExempt = new Set([
  "post /api/v1/auth/login",
  "post /api/v1/auth/register",
  "post /api/v1/auth/mfa/challenge",
  "post /api/v1/webhooks/{tenant_id}/{provider}"
]);

const allowedContentTypes = new Set([
  "application/json",
  "application/problem+json",
  "application/octet-stream",
  "text/plain",
  "text/event-stream"
]);

async function exists(file) {
  try {
    await access(file);
    return true;
  } catch {
    return false;
  }
}

async function collectGoSources(directory) {
  const entries = await readdir(directory, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const target = path.join(directory, entry.name);
    if (entry.isDirectory()) {
      files.push(...await collectGoSources(target));
    } else if (entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) {
      files.push(target);
    }
  }
  return files;
}

function countMatches(sources, pattern) {
  let total = 0;
  for (const source of sources) {
    total += (source.match(pattern) || []).length;
  }
  return total;
}

function collectDateTimeFields(node, propertyName, found) {
  if (Array.isArray(node)) {
    for (const item of node) collectDateTimeFields(item, propertyName, found);
    return;
  }
  if (node && typeof node === "object") {
    if (node.format === "date-time") found.push(propertyName);
    for (const [key, value] of Object.entries(node)) {
      collectDateTimeFields(value, key, found);
    }
  }
}

test("G6 契约版本为 OpenAPI 3.1.x 或 3.2.x", () => {
  assert.match(spec.openapi, /^3\.(1|2)\.\d+$/, `OpenAPI 版本不合规: ${spec.openapi}`);
});

test("G6 JSON Schema 方言若显式声明必须为 2020-12", () => {
  if (spec.jsonSchemaDialect === undefined) return;
  assert.match(spec.jsonSchemaDialect, /2020-12/, `方言不合规: ${spec.jsonSchemaDialect}`);
});

test("G6 所有 date-time 字段以 _at 结尾并使用 RFC 3339 语义", () => {
  const fields = [];
  collectDateTimeFields(spec.components?.schemas ?? {}, "", fields);
  assert.ok(fields.length > 0, "契约中未声明任何 date-time 字段");
  for (const name of fields) {
    assert.ok(name.endsWith("_at"), `时间字段 ${name} 未以 _at 结尾`);
  }
});

test("G6 响应内容类型在允许集合内", () => {
  for (const [route, item] of Object.entries(spec.paths)) {
    for (const [method, op] of Object.entries(item)) {
      if (!op || typeof op !== "object" || !op.responses) continue;
      for (const [code, response] of Object.entries(op.responses)) {
        for (const contentType of Object.keys(response.content ?? {})) {
          assert.ok(
            allowedContentTypes.has(contentType),
            `${method.toUpperCase()} ${route} ${code} 使用了未登记的媒体类型 ${contentType}`
          );
        }
      }
    }
  }
});

test("G6 429 与 503 响应声明 Retry-After 与 X-Request-Id", () => {
  for (const name of ["TooManyRequests", "ServiceUnavailable"]) {
    const response = spec.components?.responses?.[name];
    assert.ok(response, `缺少组件响应 ${name}`);
    const headers = Object.keys(response.headers ?? {});
    assert.ok(headers.includes("Retry-After"), `${name} 缺少 Retry-After`);
    assert.ok(headers.includes("X-Request-Id"), `${name} 缺少 X-Request-Id`);
  }
});

test("G6 错误 schema 含稳定错误码且拒绝未知字段", () => {
  const schemas = spec.components?.schemas ?? {};
  const errorSchemas = Object.entries(schemas).filter(([name]) =>
    /error|problem/i.test(name)
  );
  assert.ok(errorSchemas.length > 0, "契约未定义错误 schema");
  for (const [name, schema] of errorSchemas) {
    const required = schema.required ?? [];
    assert.ok(
      required.includes("code") || required.includes("type"),
      `${name} 缺少稳定错误码字段（code 或 RFC 9457 type）`
    );
    assert.equal(schema.additionalProperties, false, `${name} 必须声明 additionalProperties: false`);
  }
});

test("G6 写操作声明幂等键，除已登记豁免", () => {
  const missing = [];
  for (const [route, item] of Object.entries(spec.paths)) {
    for (const [method, op] of Object.entries(item)) {
      if (!["post", "put", "patch", "delete"].includes(method)) continue;
      if (idempotencyExempt.has(`${method} ${route}`)) continue;
      if (!op || typeof op !== "object") continue;
      const parameters = [
        ...(op.parameters ?? []),
        ...(Array.isArray(item.parameters) ? item.parameters : [])
      ];
      const serialized = JSON.stringify(parameters);
      if (!serialized.includes("IdempotencyKey") && !serialized.includes("Idempotency-Key")) {
        missing.push(`${method.toUpperCase()} ${route}`);
      }
    }
  }
  assert.deepEqual(missing, [], `未声明幂等键的写操作: ${missing.join(", ")}`);
});

test("G6 源码解析与时限基线不得劣化", async () => {
  const sources = await Promise.all(
    (await collectGoSources(path.join(root, "internal"))).map((file) => readFile(file, "utf8"))
  );
  const background = countMatches(sources, /context\.WithTimeout\(context\.Background\(\)/g);
  const maxBytes = countMatches(sources, /http\.MaxBytesReader/g);
  const strict = countMatches(sources, /DisallowUnknownFields\(\)/g);
  assert.ok(
    background <= baseline.backgroundTimeout,
    `请求链路内不得新增 Background 重置（当前 ${background}，基线 ${baseline.backgroundTimeout}）`
  );
  assert.ok(
    maxBytes >= baseline.maxBytesReader,
    `请求体大小限制不得减少（当前 ${maxBytes}，基线 ${baseline.maxBytesReader}）`
  );
  assert.ok(
    strict >= baseline.strictDecoder,
    `严格解码不得少于基线（当前 ${strict}，基线 ${baseline.strictDecoder}）`
  );
});

test("G6 破坏性契约变更具备配置灰度开关与接入证据", async () => {
  const configGo = await readFile(path.join(root, "internal/config/config.go"), "utf8");
  const appGo = await appSources();
  const responseGo = await readFile(path.join(root, "internal/api/response.go"), "utf8");
  const idempotencyGo = await readFile(path.join(root, "internal/idempotency/middleware.go"), "utf8");
  const strictGo = await readFile(path.join(root, "internal/httpx/strictjson.go"), "utf8");
  const contextGo = await readFile(path.join(root, "internal/httpx/context.go"), "utf8");

  // 两项开关默认关闭：既有配置无需改动即保持 {code,message} 与宽松解析。
  assert.match(configGo, /type APIConf struct/);
  assert.match(configGo, /ProblemDetails\s+bool\s+`json:",default=false"`/);
  assert.match(configGo, /StrictJSON\s+bool\s+`json:",default=false"`/);
  assert.match(appGo, /SetProblemDetailsEnabled\(cfg\.API\.ProblemDetails\)/);
  assert.match(appGo, /SetStrictJSONEnabled\(cfg\.API\.StrictJSON\)/);
  assert.match(responseGo, /httpx\.WriteProblem\(w, status, httpx\.NewProblem\(/);
  assert.match(idempotencyGo, /httpx\.WriteProblem\(w, status, httpx\.NewProblem\(/);

  // 严格解析必须经统一入口 DecodeBody，关闭开关时行为与 v1 Decoder 等价。
  assert.match(strictGo, /func DecodeBody\(/);
  assert.match(strictGo, /func SetStrictJSONEnabled\(/);
  const apiSources = await Promise.all(
    (await collectGoSources(path.join(root, "internal/api"))).map((file) => readFile(file, "utf8"))
  );
  const decodeBodyUses = countMatches(apiSources, /httpx\.DecodeBody\(/g);
  assert.ok(decodeBodyUses >= 7, `统一严格解码入口接入不足: ${decodeBodyUses}`);
  // 上下文迁移必须保留请求作用域值，而非简单替换成 Background。
  assert.match(contextGo, /context\.WithoutCancel\(ctx\)/);
  assert.match(contextGo, /func DetachedFrom\(/);

  // 追踪上下文、弃用通知与显式方言必须同时落在实现与契约里。
  assert.match(appGo, /server\.Use\(httpx\.TraceContextMiddleware\)/);
  assert.match(appGo, /server\.Use\(httpx\.DeprecationMiddleware\(nil\)\)/);
  assert.equal(spec.jsonSchemaDialect, "https://json-schema.org/draft/2020-12/schema");
  assert.ok(spec.components?.headers?.Traceparent, "契约缺少 traceparent 头定义");
  assert.ok(spec.components?.headers?.Deprecation, "契约缺少 Deprecation 头定义");
  assert.ok(spec.components?.headers?.Sunset, "契约缺少 Sunset 头定义");
  assert.ok(spec.components?.schemas?.Problem, "契约缺少 RFC 9457 Problem schema");
  assert.equal(spec.components.schemas.Problem.additionalProperties, false);
  assert.ok(await exists(path.join(root, "docs/architecture/ADR-001-数据契约灰度迁移.md")), "缺少灰度迁移 ADR");
});

test("G6 母版标准组件与规范文档齐备且可追溯", async () => {
  for (const relative of [
    "internal/httpx/strictjson.go",
    "internal/httpx/problem.go",
    "internal/httpx/context.go",
    "docs/standards/数据交互与验证规范.md",
    "docs/reports/verification/20261206-数据交互标准化符合性评估.md"
  ]) {
    assert.ok(await exists(path.join(root, relative)), `缺少交付物: ${relative}`);
  }
  assert.ok(await exists(reportPath), "符合性评估报告不存在");
  for (const marker of ["RFC 9457", "RFC 9110", "RFC 3339", "RFC 9562", "G6", "D-T04"]) {
    assert.ok(standard.includes(marker), `规范文档缺少关键条款或标准编号: ${marker}`);
  }
});
