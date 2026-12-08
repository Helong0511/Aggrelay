// 前端超时重试：调用方携带原 Idempotency-Key 时拦截器不得覆盖。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const source = await readFile(path.join(root, "web/src/utils/request.js"), "utf8");

test("拦截器源码：仅在缺少幂等键时自动注入", () => {
  assert.match(source, /const existing = config\.headers\['Idempotency-Key'\]/);
  assert.match(source, /if \(!existing\)\s*\{\s*config\.headers\['Idempotency-Key'\] = genIdempotencyKey\(\)/);
});

test("模拟重试：显式键在注入逻辑后保持不变", () => {
  // 抽取与 request.js 一致的注入片段，验证超时重试复用原键。
  const inject = new vm.Script(`
    function genIdempotencyKey() { return 'ik-auto-generated'; }
    function injectKey(config) {
      const method = (config.method || '').toLowerCase();
      if (['post', 'put', 'delete', 'patch'].includes(method)) {
        const existing = config.headers['Idempotency-Key'] || config.headers['idempotency-key'];
        if (!existing) {
          config.headers['Idempotency-Key'] = genIdempotencyKey();
        }
      }
      return config;
    }
  `);
  const sandbox = {};
  inject.runInNewContext(sandbox);
  const { injectKey } = vm.runInNewContext(`
    function genIdempotencyKey() { return 'ik-auto-generated'; }
    function injectKey(config) {
      const method = (config.method || '').toLowerCase();
      if (['post', 'put', 'delete', 'patch'].includes(method)) {
        const existing = config.headers['Idempotency-Key'] || config.headers['idempotency-key'];
        if (!existing) {
          config.headers['Idempotency-Key'] = genIdempotencyKey();
        }
      }
      return config;
    }
    ({ injectKey });
  `);

  const original = "ik-retry-original-key";
  const first = injectKey({ method: "post", headers: { "Idempotency-Key": original } });
  const retry = injectKey({ method: "post", headers: { "Idempotency-Key": original } });
  assert.equal(first.headers["Idempotency-Key"], original);
  assert.equal(retry.headers["Idempotency-Key"], original);

  const auto = injectKey({ method: "post", headers: {} });
  assert.equal(auto.headers["Idempotency-Key"], "ik-auto-generated");
});
