// 按 deploy/migrations/*.sql 重新生成 sql/08_迁移版本台账.sql。
import { createHash } from "node:crypto";
import { readdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(root, "deploy/migrations");
const files = (await readdir(dir)).filter((n) => /^\d{4}_.*\.sql$/.test(n)).sort();
const rows = [];
for (const name of files) {
  const body = await readFile(path.join(dir, name));
  const version = name.replace(/\.sql$/, "");
  const checksum = createHash("sha256").update(body).digest("hex");
  rows.push(`    ('${version}', '${checksum}')`);
}
const out = `-- ============================================================================
-- Aggrelay 全量基线：迁移版本台账（由迁移文件 SHA-256 自动生成，禁止手工修改）
-- 目标 PostgreSQL 18.7 / UTF-8。
-- ============================================================================

BEGIN;

INSERT INTO schema_migrations (version, checksum) VALUES
${rows.join(",\n")}
ON CONFLICT (version) DO NOTHING;

COMMIT;
`;
await writeFile(path.join(root, "sql/08_迁移版本台账.sql"), out);
console.log(`wrote ${files.length} versions`);
