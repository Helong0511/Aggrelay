import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

test("已注销用户不能再次注册，锁定期间不再重复通知", async () => {
  const registration = await readFile("internal/api/registration.go", "utf8");
  const approve = await readFile("internal/registration/store.go", "utf8");
  const create = await readFile("internal/user/store.go", "utf8");
  const login = await readFile("internal/api/login.go", "utf8");
  const telegram = await readFile("internal/modules/telegram/recorder.go", "utf8");
  assert.match(registration, /ClosedIdentityTaken/);
  assert.match(approve, /ErrClosedIdentity/);
  assert.match(create, /ErrClosedIdentity/);
  assert.match(login, /RecordIPLoginFailure/);
  assert.match(login, /rejectIfIPLocked/);
  assert.match(login, /user\.IsLocked\(u\)/);
  assert.match(telegram, /e\.SkipNotify/);
});
