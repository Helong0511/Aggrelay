import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const utf8 = new TextDecoder("utf-8", { fatal: true });

async function exists(file) {
  try {
    await access(file);
    return true;
  } catch {
    return false;
  }
}

async function collect(directory) {
  if (!(await exists(directory))) return [];
  const entries = await readdir(directory, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const target = path.join(directory, entry.name);
    if (entry.isDirectory()) files.push(...await collect(target));
    else files.push(target);
  }
  return files;
}

const required = [
  "README.md",
  "docs/README.md",
  "docs/architecture/initial-assessment.md",
  "docs/architecture/version-policy.md",
  "docs/reports/environment/windows-20261126.md",
  "docs/deployment/server-resource-budget.md",
  "docs/database/connection-architecture.md",
  "docs/decisions/ADR-0001-database-pool.md",
  "docs/decisions/ADR-0002-phase4-before-g3.md",
  "docs/components/backend/go.md",
  "docs/api/openapi.json",
  "docs/reports/verification/20261126-stage-4-skeleton.md",
  "docs/reports/verification/20261127-stage-5-files-skeleton.md",
  "docs/reports/verification/20261128-real-dependency-integration.md",
  "docs/standards/phase-gates.md",
  "docs/testing/test-strategy.md",
  "tests/README.md",
  "提示词/Cursor_Go_4核8G高并发后台框架_官方核验完整修订版_20261120.md"
];

test("G1 必需文档真实存在", async () => {
  for (const relative of required) {
    assert.ok(await exists(path.join(root, relative)), `缺少文档: ${relative}`);
  }
});

test("交付文本为严格 UTF-8 且不含替换字符或 NUL", async () => {
  const files = [path.join(root, "README.md")];
  for (const directory of ["docs", "tests", "configs", "deploy", "scripts", ".github", "cmd", "internal"]) {
    files.push(...await collect(path.join(root, directory)));
  }
  files.push(path.join(root, required.at(-1)));
  for (const file of files) {
    const bytes = await readFile(file);
    let text;
    assert.doesNotThrow(() => { text = utf8.decode(bytes); }, `非法 UTF-8: ${file}`);
    assert.ok(!text.includes("\uFFFD"), `发现 Unicode 替换字符: ${file}`);
    assert.ok(!text.includes("\0"), `发现 NUL: ${file}`);
  }
});

test("Markdown 相对链接均指向真实文件", async () => {
  const markdownFiles = [path.join(root, "README.md"), ...await collect(path.join(root, "docs")), path.join(root, "tests/README.md")];
  for (const file of markdownFiles.filter((name) => name.endsWith(".md"))) {
    const text = await readFile(file, "utf8");
    for (const match of text.matchAll(/\[[^\]]+\]\(([^)]+)\)/g)) {
      const target = match[1].trim();
      if (/^(https?:|mailto:|file:|#)/.test(target)) continue;
      const clean = decodeURIComponent(target.split("#")[0]);
      if (!clean) continue;
      assert.ok(await exists(path.resolve(path.dirname(file), clean)), `失效链接: ${path.relative(root, file)} -> ${target}`);
    }
  }
});

test("状态和秘密边界未被伪装", async () => {
  const readme = await readFile(path.join(root, "README.md"), "utf8");
  const gates = await readFile(path.join(root, "docs/standards/phase-gates.md"), "utf8");
  const spec = await readFile(path.join(root, required.at(-1)), "utf8");
  assert.match(readme, /不具备运行、部署或上线条件/);
  assert.match(gates, /真实 Ubuntu 验证未执行/);
  assert.ok(!spec.includes("https://www.pgbouncer.org/2026/10/14/pgbouncer-1-26-1"), "仍包含错误的 PgBouncer 链接");
  const environment = await readFile(path.join(root, "docs/reports/environment/windows-20261126.md"), "utf8");
  assert.match(environment, /PostgreSQL\) 15\.17/);
  assert.match(environment, /Redis server v=3\.0\.504/);
  assert.match(environment, /不等于软件未安装/);
  const files = [path.join(root, "README.md"), ...await collect(path.join(root, "docs")), ...await collect(path.join(root, "configs"))];
  for (const file of files) {
    const text = await readFile(file, "utf8");
    assert.ok(!/-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/.test(text), `发现私钥: ${file}`);
    assert.ok(!/\b(?:ghp|github_pat)_[A-Za-z0-9_]{20,}\b/.test(text), `发现疑似 GitHub Token: ${file}`);
  }
});
