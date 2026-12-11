import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

test("登录失败时在登录页展示后端返回的原因", async () => {
  const request = await read("web/src/utils/request.js");
  assert.match(request, /\/api\/v1\/auth\/login/);
  assert.match(request, /\/api\/v1\/auth\/mfa\/challenge/);
  assert.match(request, /loginAttempt/);
  assert.match(request, /notify\.error\(classified\.message\)/);

  const login = await read("web/src/views/Login.vue");
  assert.match(request, /notify\.error\(classified\.message\)/);
  assert.doesNotMatch(login, /loginError/);
  assert.doesNotMatch(login, /el-alert/);
});
