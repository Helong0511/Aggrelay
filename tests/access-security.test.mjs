import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

test("登录与注册页可以查看并解除临时锁定的来源 IP", async () => {
  const page = await readFile("web/src/views/AccessSecurity.vue", "utf8");
  const nav = await readFile("web/src/config/navigation.js", "utf8");
  assert.match(nav, /path: '\/access'/);
  assert.match(nav, /accessSecurity/);
  assert.match(page, /临时锁定的来源 IP/);
  assert.match(page, /\/api\/v1\/users\/login-ip-unlock/);
  assert.match(page, /解除该来源锁定/);
  assert.match(page, /注册审核/);
  assert.match(page, /通过后分配的角色/);
});
