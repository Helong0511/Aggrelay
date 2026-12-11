import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

test("超级管理员可以查看并解除临时登录锁定", async () => {
  const users = await readFile("web/src/views/Users.vue", "utf8");
  const panel = await readFile("web/src/components/UserLifecyclePanel.vue", "utf8");
  const login = await readFile("internal/api/login.go", "utf8");
  assert.match(users, /临时登录锁定/);
  assert.match(users, /\/api\/v1\/users\/login-locks/);
  assert.match(users, /login-unlock/);
  assert.match(panel, /解除锁定/);
  assert.doesNotMatch(login, /管理员和超级管理员账号同样适用/);
});
