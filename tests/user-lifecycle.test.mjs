// 用户生命周期静态门禁：状态机常量、路由、权限与前端入口同源。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PERMISSION_CATALOG } from "../web/src/config/permission-catalog.js";
import { TEXT_CATALOG } from "../web/src/i18n/text-catalog.js";
import { appSources } from "./gates/_app-sources.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

const [
  statusGo, loginGo, lifecycleGo, appGo, usersVue, panelVue, migration,
  challengeInvalidateGo, storeGo
] = await Promise.all([
  read("internal/userlife/status.go"),
  read("internal/api/login.go"),
  read("internal/api/lifecycle.go"),
  appSources(),
  read("web/src/views/Users.vue"),
  read("web/src/components/UserLifecyclePanel.vue"),
  read("deploy/migrations/0027_user_lifecycle.sql"),
  read("internal/userx/challenge_invalidate.go"),
  read("internal/userlife/store.go")
]);

const statuses = ["active", "pending", "frozen", "disabled", "closing", "closed", "locked"];
const ops = [
  "freeze", "unfreeze", "disable", "restore", "lock",
  "close_request", "close_cancel", "close_confirm", "restore_closed"
];

test("生命周期状态常量与迁移 CHECK 一致", () => {
  for (const status of statuses) {
    assert.match(statusGo, new RegExp(`"${status}"`));
    assert.match(migration, new RegExp(`'${status}'`));
  }
  assert.match(migration, /CREATE TABLE IF NOT EXISTS user_status_logs/);
  assert.match(migration, /aggrelay_reject_user_status_log_mutation/);
});

test("登录按状态返回专用业务码", () => {
  for (const code of [
    "account_frozen", "account_disabled", "account_closing",
    "account_closed", "account_pending", "account_locked"
  ]) {
    assert.match(loginGo, new RegExp(`"${code}"`));
  }
  assert.match(loginGo, /rejectAccountStatus/);
});

test("生命周期路由与权限清单同源", () => {
  const objects = [
    "/api/v1/user-lifecycle",
    "/api/v1/user-lifecycle/freeze",
    "/api/v1/user-lifecycle/unfreeze",
    "/api/v1/user-lifecycle/disable",
    "/api/v1/user-lifecycle/restore",
    "/api/v1/user-lifecycle/lock",
    "/api/v1/user-lifecycle/close",
    "/api/v1/user-lifecycle/close-confirm",
    "/api/v1/user-lifecycle/restore-closed"
  ];
  for (const object of objects) {
    assert.ok(PERMISSION_CATALOG.some((e) => e.object === object), `前端清单缺少 ${object}`);
    assert.match(appGo, new RegExp(object.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")));
  }
  assert.match(appGo, /lifecycle\/freeze/);
  assert.match(appGo, /lifecycle\/close\/confirm/);
  assert.match(lifecycleGo, /OperationFreeze/);
});

test("前端用户页接入生命周期面板与状态文案", () => {
  assert.match(usersVue, /UserLifecyclePanel/);
  assert.match(usersVue, /待激活/);
  assert.match(usersVue, /冻结/);
  assert.match(usersVue, /注销中/);
  assert.match(panelVue, /lifecycle\/freeze/);
  assert.match(panelVue, /restore-closed/);
  for (const key of ["冻结账户", "确认注销", "查看状态变更记录", "账户生命周期"]) {
    assert.ok(TEXT_CATALOG.en[key], `TEXT_CATALOG.en 缺少 ${key}`);
  }
  for (const op of ops) {
    assert.match(statusGo, new RegExp(`"${op}"`));
  }
});

test("状态迁移后置钩子清理 MFA 挑战态并吊销归属开放 API Key", () => {
  assert.match(storeGo, /WithAfterTransition/);
  assert.match(storeGo, /runAfterTransitionHooks/);
  assert.match(challengeInvalidateGo, /InvalidateLoginChallenges/);
  assert.match(appGo, /WithAfterTransition/);
  assert.match(appGo, /InvalidateLoginChallenges/);
  assert.match(appGo, /RevokeKeysForUser/);
  assert.match(appGo, /IsRestrictiveOperation/);
});
