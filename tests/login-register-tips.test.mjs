import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

test("登录页与注册页使用各自的提示", async () => {
  const login = await read("web/src/views/Login.vue");
  const register = await read("web/src/views/Register.vue");
  const i18n = await read("web/src/i18n/index.js");

  assert.match(login, /t\('loginTip'\)/);
  assert.doesNotMatch(login, /registerTip/);
  assert.match(register, /t\('registerTip'\)/);
  assert.doesNotMatch(register, /loginTip/);

  assert.match(i18n, /loginTip: '连续登录失败会暂时锁定账户或来源地址/);
  assert.match(i18n, /registerTip: '注册后需管理员审核通过方可登录，系统会记录注册时间与来源地址。'/);
  assert.doesNotMatch(i18n, /registerTip: '[^']*连续登录失败/);
  assert.doesNotMatch(i18n, /loginTip: '[^']*注册后需管理员/);
});
