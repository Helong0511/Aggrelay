// G17 全量数据库基线门禁（阶段 10）。
//
// 锁死五条底线：
//   ① sql/ 全量建库脚本与 deploy/migrations 是同一套结构，不是第二套 schema 事实源；
//   ② schema_migrations 台账的版本与 SHA-256 必须与真实迁移文件逐条一致；
//   ③ 表 / 字段 / 索引 / 约束 / 视图 / 数据库事件全部覆盖，无遗漏、无凭空新增；
//   ④ 功能点、角色与策略基线四处同源，初始化数据不含任何账号或口令；
//   ⑤ 说明文档包含 SQL 语句与完整创建/验收方法，verify.sql 清单与迁移同步。
//
// 真实执行：用 Node crypto 实时计算 deploy/migrations/*.sql 的 SHA-256，解析 SQL 文本做集合运算。
// 边界：不连接数据库、不执行 SQL、不证明 DDL 在 PostgreSQL 18.7 上可执行；
//       实跑证据由 sql/verify.sql 在独立临时库执行并留档。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};
const uniq = (items) => [...new Set(items)].sort();
const names = (text, re) => uniq([...text.matchAll(re)].map((m) => m[1]));
const sameSet = (a, b) => a.length === b.length && a.every((x, i) => x === b[i]);

const [
  sql01, sql02, sql03, sql04, sql05, sql06, sql07, sql08,
  install, verify, sqlReadme, workflow, makefile, gatesDoc, docIndex, readme,
  appGo, catalogJs, bootstrapGo, migrateGo
] = await Promise.all([
  read("sql/01_创建数据库.sql"), read("sql/02_创建表结构.sql"),
  read("sql/03_创建约束.sql"), read("sql/04_创建索引.sql"),
  read("sql/05_创建函数与触发器.sql"), read("sql/06_创建脱敏视图.sql"),
  read("sql/07_初始化数据.sql"), read("sql/08_迁移版本台账.sql"),
  read("sql/install.sql"), read("sql/verify.sql"), read("sql/README.md"),
  read(".github/workflows/quality.yml"), read("Makefile"),
  read("docs/standards/阶段门禁.md"), read("docs/README.md"), read("README.md"),
  await appSources(), read("web/src/config/permission-catalog.js"),
  read("internal/bootstrap/bootstrap.go"), read("internal/migrate/migrate.go")
]);

const migrationDir = "deploy/migrations";
const migrationFiles = (await readdir(path.join(root, migrationDir)))
  .filter((n) => /^\d{4}_.*\.sql$/.test(n)).sort();
const migrationTexts = await Promise.all(
  migrationFiles.map((n) => read(`${migrationDir}/${n}`)));
const migrationText = migrationTexts.join("\n");

// 迁移最终态对象清单（事实源）
const migTables = names(migrationText, /CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(\w+)/gi);
const migIndexes = names(migrationText, /CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+(\w+)/gi);
const migViews = names(migrationText, /CREATE\s+OR\s+REPLACE\s+VIEW\s+(\w+)/gi);
const migAdded = names(migrationText, /ADD\s+CONSTRAINT\s+(\w+)/gi);
const migTriggerTables = uniq([...migrationText.matchAll(
  /FOREACH\s+target\s+IN\s+ARRAY\s+ARRAY\[([\s\S]*?)\]\s*LOOP/g)]
  .flatMap((m) => [...m[1].matchAll(/'(\w+)'/g)].map((x) => x[1])));

// sql/ 基线对象清单
const sqlTables = names(sql02, /CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(\w+)/gi);
const sqlIndexes = names(sql04, /CREATE\s+(?:UNIQUE\s+)?INDEX\s+IF\s+NOT\s+EXISTS\s+(\w+)/gi);
const sqlViews = names(sql06, /CREATE\s+OR\s+REPLACE\s+VIEW\s+(\w+)/gi);
const sqlAdded = names(sql03, /ADD\s+CONSTRAINT\s+(\w+)/gi);
const sqlTriggerTables = uniq([...sql05.matchAll(
  /FOREACH\s+target\s+IN\s+ARRAY\s+ARRAY\[([\s\S]*?)\]\s*LOOP/g)]
  .flatMap((m) => [...m[1].matchAll(/'(\w+)'/g)].map((x) => x[1])));

test("G17-01 sql/ 文件齐备、严格 UTF-8、不含破坏性 DDL 与真实秘密", async () => {
  const requiredFiles = [
    "README.md", "01_创建数据库.sql", "02_创建表结构.sql",
    "03_创建约束.sql", "04_创建索引.sql",
    "05_创建函数与触发器.sql", "06_创建脱敏视图.sql",
    "07_初始化数据.sql", "08_迁移版本台账.sql", "09_创建超级管理员.sql",
    "install.sql", "verify.sql"
  ];
  for (const f of requiredFiles) {
    assert.ok(await exists(`sql/${f}`), `缺少 sql/${f}`);
    const bytes = await readFile(path.join(root, "sql", f));
    assert.doesNotThrow(() => new TextDecoder("utf-8", { fatal: true }).decode(bytes),
      `sql/${f} 不是严格 UTF-8`);
    assert.ok(!bytes.includes(0), `sql/${f} 含 NUL`);
  }

  const sqlFiles = requiredFiles.filter((f) => f.endsWith(".sql"));
  for (const f of sqlFiles) {
    const text = await read(`sql/${f}`);
    assert.ok(!/\bDROP\s+TABLE\b/i.test(text), `sql/${f} 不得 DROP TABLE`);
    assert.ok(!/\bTRUNCATE\b/i.test(text), `sql/${f} 不得 TRUNCATE`);
    assert.ok(!/\bDROP\s+COLUMN\b/i.test(text), `sql/${f} 不得 DROP COLUMN`);
    assert.ok(!/\bDELETE\s+FROM\s+(users|files|tasks|audit_logs|casbin_rule|tenants)\b/i.test(text),
      `sql/${f} 不得删除业务表数据`);
  }

  const allText = [sqlReadme, ...await Promise.all(sqlFiles.map((f) => read(`sql/${f}`)))].join("\n");
  const allowedIPs = new Set(["127.0.0.1", "0.0.0.0", "255.255.255.255"]);
  for (const m of allText.matchAll(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g)) {
    const ip = m[0];
    const doc = /^(192\.0\.2|198\.51\.100|203\.0\.113)\./.test(ip);
    assert.ok(allowedIPs.has(ip) || doc, `sql/ 出现非保留 IP: ${ip}`);
  }
  assert.ok(!/-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/.test(allText), "sql/ 出现私钥");
  assert.ok(!/\b(?:ghp|github_pat)_[A-Za-z0-9_]{20,}\b/.test(allText), "sql/ 出现疑似 GitHub Token");
  assert.ok(!/https?:\/\/(?!.*example\.(?:com|org|net))[a-z0-9-]+\.(?:com|cn|net|org)\//i.test(allText),
    "sql/ 出现非示例真实域名");
});

test("G17-02 迁移版本台账的版本集合与 SHA-256 与真实迁移逐条一致", () => {
  const ledger = [...sql08.matchAll(/^\s*\('(\d{4}_[^']+)',\s*'([0-9a-f]{64})'\)/gm)]
    .map((m) => ({ version: m[1], checksum: m[2] }));
  assert.equal(ledger.length, migrationFiles.length,
    "台账条数与迁移文件数不一致（新增迁移必须重新生成 08_迁移版本台账.sql）");
  const expected = migrationFiles.map((n, i) => ({
    version: n.replace(/\.sql$/, ""),
    checksum: createHash("sha256").update(migrationTexts[i]).digest("hex")
  }));
  const map = new Map(ledger.map((x) => [x.version, x.checksum]));
  for (const e of expected) {
    assert.equal(map.get(e.version), e.checksum,
      `迁移 ${e.version} 的台账 SHA-256 与真实文件不一致`);
  }
  assert.ok(sameSet(uniq(ledger.map((x) => x.version)), uniq(expected.map((x) => x.version))),
    "台账版本集合与迁移文件不一致");
  assert.match(sql02, /CREATE TABLE IF NOT EXISTS schema_migrations/, "缺少迁移台账表定义");
  assert.match(sql02, /checksum TEXT NOT NULL/, "台账表缺少 checksum 列");
  assert.match(migrateGo, /const TableName = "schema_migrations"/,
    "Go 迁移执行器的版本表名必须与基线一致");
  assert.match(migrateGo, /CREATE TABLE IF NOT EXISTS schema_migrations/,
    "Go 迁移执行器的建表语句必须与基线一致");
  assert.match(migrateGo, /sha256\.Sum256/, "迁移校验和必须使用 SHA-256");
  assert.match(migrateGo, /已应用但文件内容已变化/,
    "迁移执行器必须拒绝已应用迁移被篡改");
});

test("G17-03 表集合与迁移最终态一致，不引入第二套结构", () => {
  const expected = uniq([...migTables, "schema_migrations"]);
  assert.ok(sameSet(sqlTables, expected),
    `表集合不一致：迁移最终态 ${expected.length} 张，基线 ${sqlTables.length} 张`);
  assert.equal(sqlTables.length, 41, "标准平台应为 41 张表（含登录会话追踪表）");
  // 关键字段合并：0001 基础 + 0016 详细设置 + 0018 主体类型
  for (const col of ["subject_type", "parent_user_id", "external_ref", "profile",
    "display_name", "must_change_password", "password_hash", "deleted_at",
    "security_epoch"]) {
    assert.match(sql02, new RegExp(`\\b${col}\\b`), `users 缺少字段 ${col}`);
  }
  assert.match(sql02, /COMMENT ON COLUMN users\.subject_type/, "主体类型约定未写入数据库字典");
  assert.match(sql02, /平台用户与代理\/客户\/下游共用/, "未声明统一用户主体模型");
  // 不给 tenant_id 加迁移中不存在的外键
  assert.ok(!/FOREIGN KEY \(tenant_id\) REFERENCES tenants/.test(sql02 + sql03),
    "不得新增迁移中不存在的 tenant_id → tenants 外键");
});

test("G17-04 索引全部覆盖且无凭空新增", () => {
  assert.ok(sameSet(sqlIndexes, migIndexes),
    `索引集合不一致：迁移 ${migIndexes.length} 个，基线 ${sqlIndexes.length} 个`);
  assert.equal(sqlIndexes.length, 66, "索引数量应为 66（含登录会话追踪索引）");
  for (const key of ["users_profile_gin_idx", "users_tenant_username_uniq",
    "casbin_rule_p_tenant_subject_idx", "casbin_rule_g_tenant_user_idx",
    "sys_event_outbox_claim_idx", "user_external_tenant_provider_uid_uniq",
    "api_endpoint_keys_owner_idx"]) {
    assert.ok(sqlIndexes.includes(key), `缺少关键索引 ${key}`);
  }
  assert.match(sql04, /USING GIN \(profile\)/, "缺少 profile 的 GIN 索引");
});

test("G17-05 27 个追加具名约束与外键全部覆盖", () => {
  assert.ok(sameSet(sqlAdded, migAdded),
    `追加约束集合不一致：迁移 ${migAdded.length} 个，基线 ${sqlAdded.length} 个`);
  assert.equal(sqlAdded.length, 27, "追加具名约束应为 27 个");
  for (const key of ["users_subject_type_check", "users_parent_user_fk",
    "user_external_provider_fk", "casbin_rule_domain_check", "audit_logs_after_check"]) {
    assert.ok(sqlAdded.includes(key), `缺少关键约束 ${key}`);
  }
  assert.match(sql03, /NOT VALID/, "必须说明迁移 NOT VALID 与基线完全生效的差异");
  assert.ok(!/\bNOT VALID\b/.test(sql03.replace(/^--.*$/gm, "")),
    "基线面向全新空库，约束必须完全生效");
  assert.match(sql02, /CONSTRAINT tasks_tenant_id_unique UNIQUE \(tenant_id, id\)/,
    "缺少任务复合唯一键");
});

test("G17-06 6 个脱敏视图与 12 个数据库事件全部覆盖", () => {
  assert.ok(sameSet(sqlViews, migViews), "视图集合与迁移不一致");
  assert.equal(sqlViews.length, 6, "脱敏只读视图应为 6 个");
  for (const v of ["v_user_settings", "v_roles_catalog", "v_permission_catalog",
    "v_user_extensions", "v_user_mfa_status", "v_user_external_identities"]) {
    assert.ok(sqlViews.includes(v), `缺少视图 ${v}`);
  }
  assert.ok(sameSet(sqlTriggerTables, migTriggerTables),
    "updated_at 触发器覆盖表清单与迁移不一致");
  assert.equal(sqlTriggerTables.length, 12, "数据库事件（BEFORE UPDATE 触发器）应为 12 个");
  assert.match(sql05, /CREATE OR REPLACE FUNCTION aggrelay_set_updated_at\(\)/,
    "缺少统一 updated_at 触发器函数");
  assert.match(sql05, /BEFORE UPDATE ON public/, "缺少 BEFORE UPDATE 事件定义");
  // 视图输出列脱敏：以 AS 别名形式投影的敏感列必须为零
  assert.ok(!/\bAS\s+(?:password_hash|totp_secret_enc|pending_secret_enc|recovery_codes|last_challenge_jti|credential_ref|access_token|refresh_token)\b/i.test(sql06),
    "视图不得投影密钥、令牌或密码列");
  assert.match(sql06, /AS has_secret/, "MFA 视图必须以布尔派生列表达密钥状态");
  assert.match(sql06, /AS has_credential_ref/, "第三方绑定视图必须只输出布尔引用标记");
  assert.match(sql05, /CREATE EVENT TRIGGER/, "文档化的 DDL 事件触发器模板缺失");
  assert.match(sql05, /pg_cron|定时任务/, "未说明 PostgreSQL 无 CREATE EVENT 的边界");
});

test("G17-07 数据库、角色、字符集与时区创建语句完整", () => {
  for (const stmt of ["CREATE ROLE", "CREATE DATABASE", "ENCODING 'UTF8'", "TEMPLATE template0",
    "SET timezone TO 'UTC'", "REVOKE ALL ON DATABASE", "GRANT CONNECT, TEMPORARY"]) {
    assert.ok(sql01.includes(stmt), `01_创建数据库.sql 缺少 ${stmt}`);
  }
  assert.match(sql01, /NOSUPERUSER NOCREATEDB NOCREATEROLE/, "应用角色必须最小权限");
  assert.ok(!/\bBEGIN\s*;/i.test(sql01), "CREATE DATABASE 不能在事务块内执行");
  assert.match(sql01, /db_password/, "口令必须经 psql 变量/环境变量注入");
  assert.match(sql01, /db_locale/, "01 必须支持 -v db_locale 注入：Windows 无 C.UTF-8 locale");
  assert.ok(!/PASSWORD\s+'[A-Za-z0-9!@#$%^&*_.\-]{16,}'/.test(sql01),
    "不得在 SQL 中固化真实口令");
  assert.match(sql01, /gen_random_uuid\(\)/, "必须说明 PG13+ 内置 gen_random_uuid 边界");
});

test("G17-08 初始化数据、权限清单与策略四处同源，且不内置账号", () => {
  // permission_catalog 条目：0016 的 30 条 + 0018 的 10 条 + 0023 的 1 条
  const catalogRows = [...sql07.matchAll(
    /^\s*\('(\/api\/v1\/[^']+)',\s*'(GET|POST|PUT|DELETE|PATCH)',\s*'[a-zA-Z]+',/gm)]
    .map((m) => `${m[1]} ${m[2]}`);
  assert.equal(catalogRows.length, 74, "功能点清单应为 74 条（含在线会话、强制下线与彻底删除用户）");
  const migCatalogRows = [...migrationText.matchAll(
    /^\s*\('(\/api\/v1\/[^']+)',\s*'(GET|POST|PUT|DELETE|PATCH)',\s*'[a-zA-Z]+',/gm)]
    .map((m) => `${m[1]} ${m[2]}`);
  assert.ok(sameSet(uniq(catalogRows), uniq(migCatalogRows)), "功能点清单与迁移回填不一致");

  // 每个权限点都能在真实路由与前端清单找到
  for (const p of catalogRows) {
    const [obj, act] = p.split(" ");
    assert.ok(appGo.includes(obj), `路由未登记 ${obj}`);
    assert.ok(catalogJs.includes(obj), `前端清单未登记 ${obj}`);
    assert.ok(bootstrapGo.includes(obj) || /authz|events|metrics/.test(obj),
      `bootstrap 未登记 ${obj} ${act}`);
  }

  // 策略基线：0014 + 0017 + 0019 的 INSERT 块数量
  const sqlPolicyBlocks = (sql07.match(/INSERT\s+INTO\s+casbin_rule/gi) || []).length;
  const migPolicyBlocks = (migrationText.match(/INSERT\s+INTO\s+casbin_rule/gi) || []).length;
  assert.equal(sqlPolicyBlocks, migPolicyBlocks, "Casbin 策略基线块数与迁移不一致");
  assert.equal(sqlPolicyBlocks, 21, "策略基线应为 21 个 INSERT 块（含在线会话与彻底删除用户）");
  assert.match(sql07, /ON CONFLICT DO NOTHING/, "策略基线必须幂等且不覆盖管理员自定义授权");

  assert.match(sql07, /INSERT INTO tenants/, "标准安装必须初始化首个租户");
  assert.match(sql07, /'admin',\s*'超级管理员'/, "admin 必须为超级管理员");
  assert.match(sql07, /'manager',\s*'管理员'/, "缺少管理员角色");
  assert.match(sql07, /'finance',\s*'财务'/, "缺少财务角色");
  assert.match(sql07, /'operations',\s*'营运'/, "缺少营运角色");
  assert.match(sql07, /'operator',\s*'操作员'/, "缺少操作员角色");
  assert.match(sql07, /'agent',\s*'代理'/, "缺少代理角色");
  assert.match(sql07, /'customer',\s*'客户'/, "缺少客户角色");
  assert.match(sql07, /\/api\/v1\/user-security/, "缺少超级管理员安全凭据功能点");
  assert.match(sql07, /external_identity_providers/, "缺少第三方平台目录初始化");
  assert.match(sql07, /example\.com/, "provider 端点必须使用 RFC 2606 保留示例域");
  assert.ok(!/\bINSERT\s+INTO\s+users\b/i.test(sql07), "基线不得内置任何用户账号");
  assert.ok(!/password_hash/i.test(sql07), "基线不得写入密码哈希");
  assert.match(sql07, /aggrelay-bootstrap/, "必须说明首个管理员由 bootstrap 命令创建");
  assert.match(sql07, /超级管理员/, "初始化数据必须显式创建超级管理员角色");
});

test("G17-08b 09_创建超级管理员.sql 可创建超级管理员账号且禁止明文口令", async () => {
  const sql09 = await read("sql/09_创建超级管理员.sql");
  assert.match(sql09, /超级管理员/, "必须写入超级管理员显示名");
  assert.match(sql09, /INSERT INTO users/, "必须提供创建超级管理员用户的 SQL");
  assert.match(sql09, /'g',\s*:'admin_user_id'|ptype = 'g'/, "必须绑定 g 规则到 admin");
  assert.match(sql09, /admin_password_hash/, "口令必须经变量注入哈希");
  assert.match(sql09, /\$argon2id\$/, "必须校验 Argon2id 哈希前缀");
  assert.ok(!/password_hash\s*=\s*'(?!\$argon2id\$)[^']+'/.test(sql09), "不得固化明文或假哈希");
  assert.match(install, /09_创建超级管理员/, "install 完成提示必须指向 09");
});

test("G17-09 安装与验收脚本、说明文档完整且清单同步", () => {
  for (const f of ["02_创建表结构.sql", "03_创建约束.sql", "04_创建索引.sql",
    "05_创建函数与触发器.sql", "06_创建脱敏视图.sql",
    "07_初始化数据.sql", "08_迁移版本台账.sql"]) {
    assert.match(install, new RegExp(`\\\\ir ${f.replace(/\./g, "\\.")}`),
      `install.sql 未包含 ${f}`);
  }
  assert.match(install, /ON_ERROR_STOP/, "install.sql 必须启用 ON_ERROR_STOP");
  assert.match(install, /current_database\(\)/, "install.sql 必须拒绝在维护库执行");

  const arrayItems = (varName) => {
    const m = verify.match(new RegExp(
      `v_${varName}\\s+TEXT\\[\\]\\s*:=\\s*ARRAY\\[([\\s\\S]*?)\\n\\s*\\];`));
    return m ? [...m[1].matchAll(/'([^']+)'/g)].map((x) => x[1]) : [];
  };
  assert.ok(sameSet(uniq(arrayItems("tables")), sqlTables), "verify.sql 表清单与基线不一致");
  assert.ok(sameSet(uniq(arrayItems("indexes")), sqlIndexes), "verify.sql 索引清单与基线不一致");
  assert.ok(sameSet(uniq(arrayItems("views")), sqlViews), "verify.sql 视图清单与基线不一致");
  assert.ok(sameSet(uniq(arrayItems("triggers")),
    sqlTriggerTables.map((t) => `trg_${t}_updated_at`)), "verify.sql 触发器清单与基线不一致");
  assert.ok(sameSet(uniq(arrayItems("constraints")), sqlAdded),
    "verify.sql 约束清单与基线不一致");
  assert.match(verify, /RAISE EXCEPTION/, "verify.sql 必须含失败即中断的断言");
  assert.match(verify, /VERIFY_OK/, "verify.sql 必须输出成功标记");
  assert.match(verify, /convalidated = false/, "verify.sql 必须校验约束完全生效");
  assert.match(verify, /information_schema\.columns/, "verify.sql 必须校验视图脱敏");

  // 说明文档：结构、SQL 语句、创建方法、验收、边界
  for (const kw of ["CREATE ROLE", "CREATE DATABASE", "CREATE TABLE", "CREATE INDEX",
    "CREATE TRIGGER", "CREATE OR REPLACE VIEW", "INSERT INTO tenants",
    "aggrelay-bootstrap", "aggrelay-migrate", "verify.sql", "install.sql",
    "NOT VALID", "pg_cron", "schema_migrations", "subject_type"]) {
    assert.ok(sqlReadme.includes(kw), `sql/README.md 缺少关键内容 ${kw}`);
  }
  assert.match(sqlReadme, /## 4\. 标准安装/, "说明文档缺少标准安装步骤");
  assert.match(sqlReadme, /## 9\. 事件/, "说明文档缺少数据库事件章节");
  assert.match(sqlReadme, /## 13\. 验收方法/, "说明文档缺少验收章节");
  assert.match(sqlReadme, /证据边界/, "说明文档缺少证据边界声明");
  assert.ok(sqlReadme.length > 8000, "说明文档不够详细");
});

test("G17-10 G17 已接入 CI、Makefile、阶段门禁、文档索引与 README", () => {
  assert.match(workflow, /sql-baseline\.test\.mjs/, "CI 未运行 G17");
  assert.match(makefile, /tests\/gates\/\*\.test\.mjs/, "Makefile 通配未覆盖 G17");
  assert.match(gatesDoc, /## G17/, "阶段门禁规范未登记 G17");
  const highest = Math.max(...[...gatesDoc.matchAll(/^## (G\d+)\b/gm)]
    .map((m) => Number(m[1].slice(1))));
  assert.match(docIndex, new RegExp(`G1～G${highest}\\b`), "文档索引未更新门禁编号范围");
  assert.match(readme, new RegExp(`G1～G${highest}\\b`), "README 未同步门禁编号");
  assert.match(docIndex, /sql\/README\.md/, "文档索引未登记全量建库说明文档");
  assert.match(gatesDoc, /全量数据库基线/, "阶段门禁缺少 G17 主题说明");
  assert.match(sqlReadme, /G17/, "说明文档未声明验证门禁");
});

test("G17-11 首个管理员引导命令与实际 CLI 参数一致且口令不落命令行", async () => {
  const sources = [
    ["sql/install.sql", install],
    ["sql/09_创建超级管理员.sql", await read("sql/09_创建超级管理员.sql")],
    ["sql/README.md", sqlReadme],
    ["docs/deployment/生产部署指南.md", await read("docs/deployment/生产部署指南.md")]
  ];
  for (const [name, text] of sources) {
    assert.doesNotMatch(text, /-tenant-id\b/, `${name} 使用了不存在的 -tenant-id 参数（实际为 -tenant）`);
    assert.doesNotMatch(text, /-password\s+'/, `${name} 把明文口令放在命令行参数中（实际只支持 -password-stdin）`);
  }
  assert.match(install, /-password-stdin/, "install.sql 完成提示未使用标准输入传口令");
  assert.match(sources[1][1], /-password-stdin/, "09 说明未使用标准输入传口令");
});

test("G17-12 列注释必须指向真实列，不得把约束关键字当作字段", () => {
  const columns = new Map();
  for (const m of sql02.matchAll(
    /CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(\w+)\s*\(([\s\S]*?)\n\);/gi)) {
    const set = new Set();
    for (const line of m[2].split("\n")) {
      const text = line.trim();
      if (!text || text.startsWith("--") ||
        /^(CONSTRAINT|CHECK|PRIMARY|UNIQUE|FOREIGN|REFERENCES|EXCLUDE|ON)\b/i.test(text)) continue;
      const col = text.match(/^([A-Za-z_][A-Za-z0-9_]*)\s+[A-Za-z]/);
      if (col) set.add(col[1].toLowerCase());
    }
    columns.set(m[1], set);
  }
  const comments = [...sql02.matchAll(/^COMMENT ON COLUMN (\w+)\.([A-Za-z_][A-Za-z0-9_]*)\b/gm)];
  assert.ok(comments.length > 300, "表结构脚本的列注释数量异常");
  for (const [, table, col] of comments) {
    assert.ok(columns.has(table), `列注释引用了不存在的表 ${table}`);
    assert.ok(columns.get(table).has(col.toLowerCase()),
      `列注释 ${table}.${col} 指向不存在的列：install.sql 会在任何 PostgreSQL 上失败`);
  }
});
