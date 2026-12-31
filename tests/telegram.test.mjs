import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

test("Telegram 模块代码集中在独立目录", async () => {
  const files = await readdir(path.join(root, "internal/modules/telegram"));
  for (const name of ["doc.go", "store.go", "service.go", "handler.go", "client.go", "recorder.go", "module.go", "crypto.go"]) {
    assert.ok(files.includes(name), `缺少 ${name}`);
  }
  const page = await read("web/src/modules/telegram/TelegramNotify.vue");
  assert.match(page, /\/api\/v1\/telegram\/settings/);
  assert.match(page, /总开关/);
});

test("Telegram 总开关默认开启且配置写入数据表，但不存在默认凭据", async () => {
  const migration = await read("deploy/migrations/0034_telegram_notify.sql");
  assert.match(migration, /enabled BOOLEAN NOT NULL DEFAULT true/);
  assert.match(migration, /CREATE TABLE IF NOT EXISTS telegram_settings/);
  assert.match(migration, /revision BIGINT NOT NULL DEFAULT 1/);
  const service = await read("internal/modules/telegram/service.go");
  assert.match(service, /refreshChanged/);
  assert.match(service, /revision/);
  assert.match(service, /默认凭据零容忍/);
  const forbidden = new RegExp(
    ["default", "Bot", "Token"].join("") + "|" +
    ["ensure", "Default", "Token"].join("") + "|" +
    ["set", "Token", "IfEmpty"].join("")
  );
  assert.doesNotMatch(service, forbidden);
  const store = await read("internal/modules/telegram/store.go");
  assert.doesNotMatch(store, /setTokenIfEmpty/);
});
