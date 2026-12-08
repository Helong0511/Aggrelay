// G18 平台模块目录门禁：目录分层、内置模块注册与 Features 双轨。
import test from "node:test";
import assert from "node:assert/strict";
import { access, readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

test("G18-01 平台与业务模块目录分层清晰", async () => {
  for (const relative of [
    "internal/platform/doc.go",
    "internal/platform/module/module.go",
    "internal/platform/module/registry.go",
    "internal/platform/release/release.go",
    "internal/platform/entitlement/entitlement.go",
    "internal/platform/access/access.go",
    "internal/modules/doc.go",
    "internal/modules/builtin/builtin.go",
    "web/src/views/platform/Modules.vue",
  ]) {
    assert.ok(await exists(relative), `缺少 ${relative}`);
  }
});

test("G18-02 app 装配使用 builtin.Build 且暴露平台模块只读 API", async () => {
  const appGo = await read("internal/app/app.go");
  assert.match(appGo, /builtin\.Build\(features\)/, "启动必须校验内置模块启用集");
  assert.match(appGo, /\/api\/v1\/platform\/modules/, "必须注册平台模块 API");
  assert.match(appGo, /permitted\("\/api\/v1\/platform\/modules",\s*http\.MethodGet/,
    "平台模块 API 必须走 permitted()");
});

test("G18-03 迁移 0023 与 Profiles 双轨注释存在", async () => {
  const migration = await read("deploy/migrations/0023_platform_module_catalog.sql");
  assert.match(migration, /platform_modules/);
  assert.match(migration, /Features 双轨|与 Features 双轨/);
  const files = (await readdir(path.join(root, "deploy/migrations")))
    .filter((n) => /^\d{4}_.*\.sql$/.test(n));
  assert.ok(files.includes("0023_platform_module_catalog.sql"));
});
