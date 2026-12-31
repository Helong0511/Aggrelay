import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const specPath = path.join(root, "docs/api/openapi.json");
const appSourceText = await appSources();

const spec = JSON.parse(await readFile(specPath, "utf8"));

const operations = [];
for (const [route, item] of Object.entries(spec.paths)) {
  for (const [method, operation] of Object.entries(item)) {
    operations.push({ route, method, operation });
  }
}

const publicOperations = new Set([
  "get /healthz",
  "get /readyz",
  "get /metrics",
  "post /api/v1/auth/login",
  "post /api/v1/auth/register",
  "post /api/v1/auth/mfa/challenge",
  "post /api/v1/webhooks/{tenant_id}/{provider}",
  "post /api/v1/open/{tenant_id}/{endpoint_key}",
  "get /api/v1/open/{tenant_id}/{endpoint_key}",
  "put /api/v1/open/{tenant_id}/{endpoint_key}",
  "delete /api/v1/open/{tenant_id}/{endpoint_key}"
]);

// 外部回调以 HMAC 签名与外部事件标识去重替代 Idempotency-Key 与 Bearer 认证。
const signatureVerifiedRoutes = new Set([
  "/api/v1/webhooks/{tenant_id}/{provider}"
]);

function operationKey(route, method) {
  return `${method} ${route}`;
}

function resolveRef(ref) {
  assert.ok(ref.startsWith("#/"), `仅允许文档内引用: ${ref}`);
  let node = spec;
  for (const raw of ref.slice(2).split("/")) {
    const part = raw.replaceAll("~1", "/").replaceAll("~0", "~");
    node = node?.[part];
    assert.ok(node !== undefined, `引用不存在: ${ref}`);
  }
  return node;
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

test("OpenAPI 版本、服务器与操作标识有效", () => {
  assert.match(spec.openapi, /^3\.1\.\d+$/);
  assert.equal(typeof spec.info?.title, "string");
  assert.equal(typeof spec.info?.version, "string");
  assert.ok(spec.servers?.length > 0, "缺少 servers");

  for (const server of spec.servers) {
    const url = new URL(server.url);
    assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(url.hostname), `服务器必须为回环地址: ${server.url}`);
  }

  assert.ok(operations.length > 0, "契约未定义任何操作");
  const ids = new Set();
  for (const { route, method, operation } of operations) {
    assert.equal(typeof operation.operationId, "string", `${method.toUpperCase()} ${route} 缺少 operationId`);
    assert.ok(!ids.has(operation.operationId), `operationId 重复: ${operation.operationId}`);
    ids.add(operation.operationId);
    assert.ok(operation.summary, `operationId ${operation.operationId} 缺少 summary`);
  }
});

test("契约路由与应用注册路由完全一致", async () => {
  const source = appSourceText;
  const registered = new Set();
  for (const match of source.matchAll(/\{Method: http\.Method(Get|Post|Put|Patch|Delete), Path: "([^"]+)"/g)) {
    // go-zero 注册路径使用 :id 形式，契约使用 {id} 形式，此处统一后再比较。
    const routePath = match[2].replace(/:([A-Za-z0-9_]+)/g, "{$1}");
    registered.add(operationKey(routePath, match[1].toLowerCase()));
  }
  assert.ok(registered.size > 0, "未能从 app.go 提取任何路由");

  const documented = new Set(operations.map(({ route, method }) => operationKey(route, method)));
  assert.deepEqual([...documented].sort(), [...registered].sort(), "OpenAPI 路由与实际注册路由不一致");
});

test("受保护接口声明 Bearer 认证，写接口要求幂等键", () => {
  for (const { route, method, operation } of operations) {
    const key = operationKey(route, method);
    if (publicOperations.has(key)) continue;

    const schemes = (operation.security ?? []).map((item) => Object.keys(item)).flat();
    assert.ok(schemes.includes("bearerAuth"), `${key} 必须声明 bearerAuth`);
  }

  // 只有写方法要求幂等键与 409/413；只读下载等 GET 接口仅要求 Bearer 认证。
  const writeMethods = new Set(["post", "put", "patch", "delete"]);
  const idempotent = operations.filter(({ route, method }) =>
    writeMethods.has(method)
    && route.startsWith("/api/v1/")
    && !["/api/v1/auth/login", "/api/v1/auth/me", "/api/v1/auth/register",
        "/api/v1/auth/mfa/challenge"].includes(route)
    && !signatureVerifiedRoutes.has(route)
    && !route.startsWith("/api/v1/open/"));
  assert.ok(idempotent.length > 0, "未找到需要幂等的写接口");

  for (const { route, method, operation } of idempotent) {
    const key = operationKey(route, method);
    const refs = (operation.parameters ?? []).map((parameter) => parameter.$ref);
    assert.ok(refs.includes("#/components/parameters/IdempotencyKey"), `${key} 缺少 Idempotency-Key 参数`);
    assert.ok(operation.responses["409"], `${key} 缺少 409 响应`);
    assert.ok(operation.responses["413"], `${key} 缺少 413 响应`);
  }
});

test("签名回调声明完整校验头且不使用 Bearer", () => {
  const operation = spec.paths["/api/v1/webhooks/{tenant_id}/{provider}"]?.post;
  assert.ok(operation, "缺少回调接收操作");
  assert.deepEqual(operation.security, [], "回调接口不得声明 Bearer 认证");
  const names = new Set((operation.parameters ?? []).map((parameter) => parameter.name));
  for (const header of [
    "X-Webhook-Event-Id",
    "X-Webhook-Event-Type",
    "X-Webhook-Event-Version",
    "X-Webhook-Timestamp",
    "X-Webhook-Nonce",
    "X-Webhook-Signature"
  ]) {
    assert.ok(names.has(header), `回调接口缺少请求头: ${header}`);
  }
  for (const status of ["400", "401", "413", "500", "503"]) {
    assert.ok(operation.responses[status], `回调接口缺少 ${status} 响应`);
  }
});

test("文档内引用均可解析", () => {
  const refs = new Set();
  for (const match of JSON.stringify(spec).matchAll(/"\$ref":"([^"]+)"/g)) {
    refs.add(match[1]);
  }
  assert.ok(refs.size > 0, "契约未使用任何引用");
  for (const ref of refs) {
    assert.equal(typeof resolveRef(ref), "object");
  }
});

test("响应状态码合法且每个响应均有描述", () => {
  for (const { route, method, operation } of operations) {
    const key = operationKey(route, method);
    for (const [status, response] of Object.entries(operation.responses ?? {})) {
      assert.match(status, /^[1-5]\d\d$/, `${key} 状态码非法: ${status}`);
      const target = response.$ref ? resolveRef(response.$ref) : response;
      assert.ok(target.description, `${key} 的状态码 ${status} 缺少描述`);
    }
  }
});

test("文档错误码均在 Go 源码中真实使用", async () => {
  const codes = new Set();
  for (const { method, route, operation } of operations) {
    for (const code of operation["x-error-codes"] ?? []) {
      assert.match(code, /^[a-z][a-z0-9_]*$/, `${method.toUpperCase()} ${route} 错误码格式非法: ${code}`);
      codes.add(code);
    }
  }
  assert.ok(codes.size > 0, "契约未声明任何错误码");

  const files = await collectGoSources(path.join(root, "internal"));
  const source = (await Promise.all(files.map((file) => readFile(file, "utf8")))).join("\n");
  for (const code of codes) {
    assert.ok(source.includes(`"${code}"`), `错误码未在 Go 源码出现: ${code}`);
  }
});
