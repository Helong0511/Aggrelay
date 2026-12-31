import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

test("超级管理员可以查看并解除临时登录锁定", async () => {
  const users = await read("web/src/views/Users.vue");
  const locksPanel = await read("web/src/components/LoginLocksPanel.vue");
  const panel = await read("web/src/components/UserLifecyclePanel.vue");
  const login = await read("internal/api/login.go");
  assert.match(users, /LoginLocksPanel/);
  assert.match(locksPanel, /临时登录锁定/);
  assert.match(locksPanel, /\/api\/v1\/users\/login-locks/);
  assert.match(locksPanel, /login-unlock/);
  assert.match(panel, /解除锁定/);
  assert.doesNotMatch(login, /管理员和超级管理员账号同样适用/);
});
