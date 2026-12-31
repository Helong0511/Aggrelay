// G18 平台模块目录门禁：目录分层、内置模块注册与 Features 双轨。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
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
  const appGo = await appSources();
  assert.match(appGo, /builtin\.Build\(features\)/, "启动必须校验内置模块启用集");
  assert.match(appGo, /\/api\/v1\/platform\/modules/, "必须注册平台模块 API");
  assert.match(appGo, /permitted\("\/api\/v1\/platform\/modules",\s*http\.MethodGet/,
    "平台模块 API 必须走 permitted()");
  assert.match(appGo, /WithCodeResolver\(adminStore\)/, "必须启用语义权限码双轨解析");
  assert.match(appGo, /versioncheck\.Check/, "启动必须核对 V2 迁移版本");
  assert.match(appGo, /RunInitialize\(/, "启动必须调用模块 Initialize");
  assert.match(appGo, /RunStart\(/, "启动必须调用模块 Start");
  assert.match(appGo, /RunStop\(/, "关闭必须调用模块 Stop");
  assert.match(appGo, /moduleGate\.RequirePath\(\)/, "必须挂载模块路由门控");
  assert.match(appGo, /builtin\.RouteBindings\(\)/, "必须登记扩展路由绑定");
  const platformAPI = await read("internal/api/platform_modules.go");
  assert.match(platformAPI, /CollectContributions/, "平台模块 API 应返回模块贡献");
  assert.match(platformAPI, /route_bindings/, "平台模块 API 应返回路由绑定");
  const contributors = await read("internal/modules/builtin/contributors.go");
  assert.match(contributors, /systemConfigModule/, "缺少 system.config 贡献模块");
  assert.match(contributors, /systemSchedulerModule/, "缺少 system.scheduler 贡献模块");
  assert.match(contributors, /systemOpenAPIModule/, "缺少 system.openapi 贡献模块");
  const routes = await read("internal/modules/builtin/routes.go");
  assert.match(routes, /CodeFileCenter/, "路由绑定缺少文件中心");
  assert.match(routes, /CodeTaskCenter/, "路由绑定缺少任务中心");
});

test("G18-03 迁移 0023 与 Profiles 双轨注释存在", async () => {
  const migration = await read("deploy/migrations/0023_platform_module_catalog.sql");
  assert.match(migration, /platform_modules/);
  assert.match(migration, /Features 双轨|与 Features 双轨/);
  const files = (await readdir(path.join(root, "deploy/migrations")))
    .filter((n) => /^\d{4}_.*\.sql$/.test(n));
  assert.ok(files.includes("0023_platform_module_catalog.sql"));
});
