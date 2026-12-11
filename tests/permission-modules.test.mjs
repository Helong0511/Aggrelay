import test from "node:test";
import assert from "node:assert/strict";
import { PERMISSION_CATALOG } from "../web/src/config/permission-catalog.js";
import {
  PERMISSION_MODULES, selectionFromPolicies, policiesFromModules,
  uncoveredCatalogGrants, cellId, grantKey
} from "../web/src/config/permission-modules.js";

test("模块矩阵覆盖全部路由权限", () => {
  assert.deepEqual(uncoveredCatalogGrants(PERMISSION_CATALOG), []);
});

test("勾选任务审批只写入审批权限，并保留未纳入矩阵的授权", () => {
  const current = [
    { object: "/api/v1/tasks", action: "GET" },
    { object: "/custom/legacy", action: "GET" }
  ];
  const baseline = selectionFromPolicies(current);
  const draft = new Map(baseline);
  draft.set(cellId("tasks", "view"), "on");
  draft.set(cellId("tasks", "approve"), "on");
  const next = policiesFromModules(current, draft, baseline);
  const keys = new Set(next.map((item) => grantKey(item.object, item.action)));
  assert.equal(keys.has("/api/v1/tasks/approve|POST"), true);
  assert.equal(keys.has("/api/v1/tasks|POST"), false);
  assert.equal(keys.has("/custom/legacy|GET"), true);
  assert.equal(keys.has("/api/v1/tasks|GET"), true);
});

test("取消模块审批会收回对应授权", () => {
  const current = [
    { object: "/api/v1/registrations", action: "GET" },
    { object: "/api/v1/registrations", action: "POST" }
  ];
  const baseline = selectionFromPolicies(current);
  assert.equal(baseline.get(cellId("registrations", "approve")), "on");
  const draft = new Map(baseline);
  draft.set(cellId("registrations", "approve"), "off");
  const next = policiesFromModules(current, draft, baseline);
  const keys = new Set(next.map((item) => grantKey(item.object, item.action)));
  assert.equal(keys.has("/api/v1/registrations|POST"), false);
  assert.equal(keys.has("/api/v1/registrations|GET"), true);
});

test("未改动的部分授权在保存时保持原样", () => {
  const current = [{ object: "/api/v1/users", action: "GET" }];
  const baseline = selectionFromPolicies(current);
  assert.equal(baseline.get(cellId("users", "view")), "partial");
  const draft = new Map(baseline);
  const next = policiesFromModules(current, draft, baseline);
  assert.deepEqual(next, [{ object: "/api/v1/users", action: "GET" }]);
});

test("模块清单包含审批列", () => {
  const tasks = PERMISSION_MODULES.find((item) => item.id === "tasks");
  const registrations = PERMISSION_MODULES.find((item) => item.id === "registrations");
  assert.ok(tasks.actions.approve);
  assert.ok(registrations.actions.approve);
});
