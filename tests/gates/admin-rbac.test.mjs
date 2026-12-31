// G15 用户 / 角色 / 功能全可配置与数据库结构门禁。
// 阶段 8：把「用户、角色、功能都能详细修改设置」落成不变量，防止回归到硬编码角色、
// 幽灵策略、逐条非事务授权、无留痕设置变更与失控的数据库结构。
//
// 真实执行：① import 零依赖的 permission-catalog.js 并调用纯函数；
//           ② 运行时解析 app.go 的 permitted() 集合，与前端清单 / 0016 回填 /
//              0014+0017 策略基线 / bootstrap 默认权限做集合运算；
//           ③ 解析迁移 SQL 的结构约束。
// 边界：不连接数据库、不打开浏览器、不证明 SQL 在 PostgreSQL 18.7 上执行成功，
//       也不证明多实例策略实时同步。运行时行为由 go test 与线上综合测试覆盖。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  PERMISSION_CATALOG, PERMISSION_ACTIONS, ROLES,
  flattenCatalog, validateCatalogShape, permissionKey,
  toMatrixCatalog, groupForObject
} from "../../web/src/config/permission-catalog.js";
import { TEXT_CATALOG } from "../../web/src/i18n/text-catalog.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

const [
  appGo, authzGo, adminGo, rbacGo, meGo, authzHandlerGo, bootstrapGo,
  sql0016, sql0017, sql0014, sql0018, sql0019, sql0023, sql0024, sql0026, sql0027, sql0031, sql0032, sql0033, sql0034, sql0035, sql0037,
  rolesVue, usersVue, permissionsVue, auditVue, navJs, routerJs,
  workflow, gatesDoc, docIndex, spec
] = await Promise.all([
  await appSources(),
  read("internal/authz/authz.go"),
  read("internal/api/admin.go"),
  read("internal/rbac/store.go"),
  read("internal/api/me.go"),
  read("internal/api/authz.go"),
  read("internal/bootstrap/bootstrap.go"),
  read("deploy/migrations/0016_admin_configurable.sql"),
  read("deploy/migrations/0017_admin_policy_baseline.sql"),
  read("deploy/migrations/0014_role_policies.sql"),
  read("deploy/migrations/0018_user_extensions.sql"),
  read("deploy/migrations/0019_user_extension_policy_baseline.sql"),
  read("deploy/migrations/0023_platform_module_catalog.sql"),
  read("deploy/migrations/0024_role_model_super_admin.sql"),
  read("deploy/migrations/0026_v2_core_settings_scheduler_api.sql"),
  read("deploy/migrations/0027_user_lifecycle.sql"),
  read("deploy/migrations/0031_scheduler_job_delete_permission.sql"),
  read("deploy/migrations/0032_resource_schedule.sql"),
  read("deploy/migrations/0033_task_approve_permission.sql"),
  read("deploy/migrations/0034_telegram_notify.sql"),
  read("deploy/migrations/0035_login_lock_admin.sql"),
  read("deploy/migrations/0037_user_presence_and_deletion.sql"),
  read("web/src/views/Roles.vue"),
  read("web/src/views/Users.vue"),
  read("web/src/views/Permissions.vue"),
  read("web/src/views/Audit.vue"),
  read("web/src/config/navigation.js"),
  read("web/src/router/index.js"),
  read(".github/workflows/quality.yml"),
  read("docs/standards/阶段门禁.md"),
  read("docs/README.md"),
  read("docs/standards/用户角色功能设置与数据库规范.md")
]);

const methods = { Get: "GET", Post: "POST", Put: "PUT", Delete: "DELETE", Patch: "PATCH" };

function backendPermissionSet() {
  const result = new Set();
  for (const m of appGo.matchAll(/permitted\("([^"]+)",\s*http\.Method(Get|Post|Put|Delete|Patch)\b/g)) {
    result.add(`${m[1]}|${methods[m[2]]}`);
  }
  return result;
}

function frontendPermissionSet() {
  return new Set(PERMISSION_CATALOG.flatMap(
    (entry) => entry.actions.map((action) => `${entry.object}|${action}`)
  ));
}

/** 各 additive 迁移里 INSERT INTO permission_catalog ... VALUES (...) 的全部 (object, action)。
 *  已应用迁移不得改写；后续功能点由 additive 迁移追加回填。 */
function catalogSQLSet() {
  const result = new Set();
  for (const source of [sql0016, sql0018, sql0023, sql0024, sql0026, sql0027, sql0031, sql0032, sql0033, sql0034, sql0035, sql0037]) {
    for (const block of source.matchAll(/INSERT INTO permission_catalog[\s\S]*?VALUES([\s\S]*?)ON CONFLICT/g)) {
      for (const m of block[1].matchAll(/\(\s*'(\/api\/v1\/[^']+)'\s*,\s*'([A-Z]+)'/g)) {
        result.add(`${m[1]}|${m[2]}`);
      }
    }
  }
  assert.ok(result.size >= 30, "功能清单回填解析过少");
  return result;
}

/** 各迁移的 admin 策略基线（含不经过 permitted() 的 /metrics）。 */
function baselinePolicySet() {
  const result = new Set();
  for (const source of [sql0014, sql0017, sql0019, sql0023, sql0024, sql0026, sql0027, sql0031, sql0032, sql0033, sql0034, sql0035, sql0037]) {
    for (const m of source.matchAll(/\(\s*'(\/api\/v1\/[^']+)'\s*,\s*'([A-Z]+)'\s*\)/g)) {
      result.add(`${m[1]}|${m[2]}`);
    }
    for (const m of source.matchAll(/'(\/api\/v1\/[^']+)'\s*,\s*'([A-Z]+)'/g)) {
      result.add(`${m[1]}|${m[2]}`);
    }
  }
  return result;
}

function bootstrapPermissionSet() {
  const result = new Set();
  for (const m of bootstrapGo.matchAll(/\{Object:\s*"(\/api\/v1\/[^"]+)",\s*Action:\s*"([A-Z]+)"\}/g)) {
    result.add(`${m[1]}|${m[2]}`);
  }
  return result;
}

const backend = backendPermissionSet();
const frontend = frontendPermissionSet();

test("G15-01 四类权限清单同源：路由、前端、迁移回填、引导基线", () => {
  assert.ok(backend.size >= 30, `后端权限点解析过少: ${backend.size}`);
  assert.equal(frontend.size, PERMISSION_CATALOG.reduce((n, e) => n + e.actions.length, 0));
  assert.equal(validateCatalogShape(), true, "前端清单自身非法");
  assert.deepEqual([...frontend].sort(), [...backend].sort(), "前端清单与后端 permitted() 不一致");

  const catalog = catalogSQLSet();
  assert.deepEqual([...catalog].sort(), [...backend].sort(), "0016 功能清单回填与真实路由不一致");

  const baseline = baselinePolicySet();
  for (const key of backend) {
    assert.ok(baseline.has(key), `admin 策略基线缺少新增权限点: ${key}`);
  }
  assert.ok(baseline.has("/api/v1/metrics|GET"), "0014 的 /metrics 基线不得丢失");

  assert.deepEqual([...bootstrapPermissionSet()].sort(), [...backend].sort(),
    "bootstrap 默认管理员权限与真实路由不一致");
  assert.ok(!frontend.has("/metrics|GET"), "Prometheus 端点不得列入权限清单");
});

test("G15-02 0016 是纯 additive 迁移，不改写既有数据与已应用迁移", () => {
  assert.match(sql0016, /^BEGIN;/m, "0016 缺少事务边界");
  assert.match(sql0016, /^COMMIT;/m, "0016 缺少提交");
  assert.match(sql0017, /^BEGIN;[\s\S]*^COMMIT;/m, "0017 缺少事务边界");
  const forbidden = [
    /DROP\s+TABLE/i, /TRUNCATE/i, /DROP\s+COLUMN/i,
    /ALTER\s+TABLE\s+\w+\s+DROP\s+CONSTRAINT(?!\s+IF\s+EXISTS)/i,
    /DELETE\s+FROM\s+(users|audit_logs|casbin_rule|tenants)/i
  ];
  for (const pattern of forbidden) {
    assert.ok(!pattern.test(sql0016), `0016 含破坏性语句: ${pattern}`);
  }
  // 0014 已应用且 migrate.Run 校验 SHA-256：新增策略必须另开 0017，不得回写 0014。
  assert.match(sql0017, /ON CONFLICT DO NOTHING/, "0017 必须幂等补齐，不覆盖管理员自定义调整");
  assert.match(sql0017, /SELECT\s+'p',\s*'admin'/, "0017 只为 admin 补基线");
});

test("G15-03 表、字段、约束、索引、事件与视图全部补齐", () => {
  for (const table of ["CREATE TABLE IF NOT EXISTS roles", "CREATE TABLE IF NOT EXISTS permission_catalog"]) {
    assert.match(sql0016, new RegExp(table.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")), `缺少 ${table}`);
  }
  // 用户详细设置字段：每一个都要在界面上可修改（G15-07 会再校验前端）。
  const userColumns = [
    "display_name", "email", "phone", "locale", "timezone", "notes",
    "last_login_at", "password_changed_at", "must_change_password",
    "failed_login_attempts", "locked_until"
  ];
  for (const column of userColumns) {
    assert.match(sql0016, new RegExp(`ALTER TABLE users ADD COLUMN IF NOT EXISTS ${column}\\b`),
      `users 缺少字段: ${column}`);
  }
  const auditColumns = ["actor_username", "target_type", "target_id", "before_data", "after_data"];
  for (const column of auditColumns) {
    assert.match(sql0016, new RegExp(`ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS ${column}\\b`),
      `audit_logs 缺少字段: ${column}`);
  }
  // 约束与唯一性。
  for (const name of [
    "roles_name_check", "roles_tenant_name_uniq", "roles_tenant_default_uniq",
    "permission_catalog_unique", "users_email_check", "users_locale_check",
    "users_timezone_check", "audit_logs_target_check", "casbin_rule_ptype_check"
  ]) {
    assert.ok(sql0016.includes(name), `缺少约束或唯一索引: ${name}`);
  }
  assert.ok((sql0016.match(/NOT VALID/g) || []).length >= 3,
    "历史数据兼容约束必须使用 NOT VALID，避免迁移被历史行阻断");
  // 索引：键集分页、邮箱部分索引、审计三类索引、p/g 分离索引。
  for (const name of [
    "users_tenant_status_created_idx", "users_tenant_email_idx",
    "audit_logs_tenant_target_time_idx", "audit_logs_tenant_action_time_idx",
    "audit_logs_tenant_actor_time_idx", "casbin_rule_p_tenant_subject_idx",
    "casbin_rule_g_tenant_user_idx"
  ]) {
    assert.ok(sql0016.includes(name), `缺少索引: ${name}`);
  }
  // 事件（触发器）：全库原有 0 个，本迁移统一维护 updated_at。
  assert.match(sql0016, /CREATE OR REPLACE FUNCTION aggrelay_set_updated_at/, "缺少 updated_at 触发器函数");
  assert.match(sql0016, /CREATE TRIGGER %I BEFORE UPDATE/, "未挂载 BEFORE UPDATE 触发器");
  assert.match(sql0016, /'roles', 'permission_catalog', 'casbin_rule'/, "新表未纳入触发器清单");
  // 只读视图与脱敏。
  for (const view of ["v_user_settings", "v_roles_catalog", "v_permission_catalog"]) {
    assert.match(sql0016, new RegExp(`CREATE OR REPLACE VIEW ${view}\\b`), `缺少视图: ${view}`);
  }
  // 只检查视图 SELECT 列表：注释里说明「视图不暴露 password_hash」是允许的。
  const userView = sql0016.split("CREATE OR REPLACE VIEW v_user_settings AS")[1]
    ?.split("CREATE OR REPLACE VIEW")[0] || "";
  assert.ok(userView.length > 0, "缺少 v_user_settings 视图定义");
  assert.ok(!/password_hash/i.test(userView), "v_user_settings 不得暴露密码哈希列");
});

test("G15-04 Casbin p/g 列序约定在迁移、视图与代码三处一致", () => {
  assert.match(sql0016, /p 规则：v0=角色, v1=租户, v2=对象, v3=动作/, "缺少 p 规则列序声明");
  assert.match(sql0016, /g 规则：v0=用户, v1=角色, v2=租户/, "缺少 g 规则列序声明");
  assert.match(sql0016, /c\.ptype = 'g' AND c\.v2 = u\.tenant_id::text AND c\.v0 = u\.id::text/,
    "v_user_settings 的 g 规则租户列必须是 v2");
  assert.match(sql0016, /c\.ptype = 'g' AND c\.v2 = r\.tenant_id::text AND c\.v1 = r\.name/,
    "v_roles_catalog 的绑定统计必须按 v2=租户、v1=角色");
  assert.match(sql0016, /c\.ptype = 'p' AND c\.v2 = pc\.object AND c\.v3 = pc\.action/,
    "v_permission_catalog 的 in_use 必须按 p 规则 v2/v3 匹配");
  assert.match(rbacGo, /INSERT INTO casbin_rule \(ptype, v0, v1, v2, v3, v4, v5\)[\s\S]*?SELECT 'g', \$1, name, \$2, '', '', '' FROM unnest/,
    "SetUserRoles 的 g 规则批量列序错误");
  assert.match(rbacGo, /SELECT 'p', \$1, \$2, item\.object, item\.action, '', ''\s+FROM unnest/,
    "SetRolePermissions 的 p 规则批量列序错误");
  assert.match(authzGo, /AddNamedGroupingPolicy\("g", userID, role, tenantID\)/, "授权内核 g 规则列序被改动");
  assert.match(authzGo, /AddNamedPolicy\("p", role, tenantID, obj, act\)/, "授权内核 p 规则列序被改动");
});

test("G15-05 角色实体化与功能清单接口真实落地，写入口拒绝幽灵数据", () => {
  assert.match(adminGo, /func \(h \*AdminHandler\) (ListRoles|CreateRole|UpdateRole|DeleteRole)\(/,
    "缺少角色定义 CRUD");
  assert.match(adminGo, /func \(h \*AdminHandler\) (ListPermissionCatalog|UpdatePermissionPoint)\(/,
    "缺少功能清单读写");
  assert.match(adminGo, /角色未在角色定义中登记或已停用/, "写入口未校验角色已登记");
  assert.match(adminGo, /权限点未在功能清单中登记，拒绝写入幽灵策略/, "写入口未校验权限点已登记");
  assert.match(authzHandlerGo, /WithRoleCatalog/, "旧授权写入口未接入角色定义白名单");
  assert.match(authzHandlerGo, /RoleDefined\(r\.Context\(\)/, "旧授权写入口未查库校验角色");
  assert.match(rbacGo, /is_system/, "内置角色保护未落地");
  assert.match(rbacGo, /ErrRoleInUse/, "被引用角色删除保护未落地");
  assert.match(authzGo, /func \(a \*Enforcer\) RolesForUser\(/, "角色必须以 g 分组策略为权威");
  assert.match(meGo, /RoleReader|RoleLister/, "/auth/me 未改为直接读取角色绑定");
  assert.match(authzGo, /func \(a \*Enforcer\) Reload\(/, "事务提交后缺少策略重载");
  assert.match(appGo, /adminHandler, err := api\.NewAdminHandler\(adminStore, enforcer\)/, "新处理器未装配");
});

test("G15-06 设置变更与批量授权全部事务化、同事务写审计、失败回滚", () => {
  const writeMethods = ["CreateRole", "UpdateRole", "DeleteRole", "UpdatePermissionPoint",
    "UpdateUser", "SetPassword", "SetUserRoles", "SetRolePermissions"];
  for (const name of writeMethods) {
    const block = rbacGo.split(`func (s *Store) ${name}(`)[1];
    assert.ok(block, `缺少写方法: ${name}`);
    const head = block.split("\nfunc (s *Store)")[0];
    assert.match(head, /BeginTx\(/, `${name} 未开启事务`);
    assert.match(head, /insertAuditTx\(/, `${name} 未在事务内写审计`);
    assert.match(head, /tx\.Commit\(\)|return tx\.Commit\(\)/, `${name} 未提交事务`);
    assert.match(head, /defer func\(\) \{ _ = tx\.Rollback\(\) \}\(\)/, `${name} 缺少失败回滚`);
  }
  assert.match(rbacGo, /DELETE FROM casbin_rule WHERE ptype = 'g'/, "用户角色未整组替换");
  assert.match(rbacGo, /DELETE FROM casbin_rule WHERE ptype = 'p'/, "角色权限未整组替换");
  assert.match(rbacGo, /before_data, after_data/, "审计缺少变更前后快照");
  assert.match(rbacGo, /map\[string\]string\{"password": "\*\*\*"\}/, "密码重置审计必须脱敏");
  assert.match(adminGo, /reloadPolicies\(r\)/, "事务提交后未重载当前实例策略");
  assert.match(adminGo, /不能停用或锁定当前登录账号/, "缺少自锁保护");
  assert.match(spec, /多实例边界/, "规范未声明多实例策略同步边界");
});

test("G15-07 前端四个设置页把每个设置都体现出来，且只用真实接口", () => {
  assert.match(navJs, /path: '\/roles'/, "缺少角色管理菜单");
  assert.match(navJs, /path: '\/audit'/, "缺少审计菜单");
  for (const loader of ["Roles: ", "Audit: "]) {
    assert.ok(routerJs.includes(loader), `路由缺少组件映射: ${loader}`);
  }
  // 角色设置项。
  for (const key of ["display_name", "description", "is_default", "sort_order", "enabled",
    "permission_count", "user_count", "is_system"]) {
    assert.ok(rolesVue.includes(key), `角色页未体现设置: ${key}`);
  }
  // 用户设置项。
  for (const key of ["display_name", "email", "phone", "locale", "timezone", "notes",
    "must_change_password", "last_login_at", "password_changed_at", "failed_login_attempts"]) {
    assert.ok(usersVue.includes(key), `用户页未体现设置: ${key}`);
  }
  assert.match(usersVue, /\/api\/v1\/users\/\$\{/, "用户设置未走真实接口");
  assert.match(usersVue, /\/password/, "缺少重置密码");
  assert.match(usersVue, /\/api\/v1\/audit-logs/, "活动记录未走真实审计接口");
  assert.match(usersVue, /状态由服务端过滤/, "筛选边界说明缺失");
  // 权限页：动态清单、动态角色、事务接口、功能点设置编辑。
  assert.match(permissionsVue, /CATALOG_SOURCE/, "未接入服务端功能清单");
  assert.match(permissionsVue, /ROLE_SOURCE/, "未接入服务端角色定义");
  assert.match(permissionsVue, /api\.put\(`\/api\/v1\/roles\//, "未走事务批量接口");
  assert.match(permissionsVue, /CATALOG_SOURCE\}\/\$\{/, "功能点设置未走真实接口");
  assert.ok(!/api\.post\('\/api\/v1\/authz\/permissions'/.test(permissionsVue), "禁止回归逐条授权");
  // 审计页。
  assert.match(auditVue, /\/api\/v1\/audit-logs/, "审计页未调用真实接口");
  assert.match(auditVue, /target_type/, "审计页缺少目标类型筛选");
  // 事务文案必须真的登记。
  assert.ok(TEXT_CATALOG.en["本次变更在单个数据库事务内整体替换，要么全部生效，要么全部回滚。"]);
});

test("G15-08 纯函数真实执行：矩阵转换、分组回退、去重与展开", () => {
  const items = [
    { object: "/api/v1/files", action: "GET", module: "files", label: "文件列表", enabled: true, sort_order: 1 },
    { object: "/api/v1/files", action: "POST", module: "files", label: "文件上传", enabled: true, sort_order: 1 },
    { object: "/api/v1/ghost", action: "GET", module: "", label: "", enabled: false }
  ];
  const rows = toMatrixCatalog(items);
  assert.equal(rows.length, 1, "停用展示项必须被过滤");
  assert.equal(rows[0].object, "/api/v1/files");
  assert.deepEqual(rows[0].actions.sort(), ["GET", "POST"]);
  assert.equal(groupForObject("/api/v1/files"), "files");
  assert.equal(groupForObject("/api/v1/unknown"), "permissions");
  assert.deepEqual(toMatrixCatalog([]), PERMISSION_CATALOG, "接口不可用必须回退本地事实源");
  assert.equal(flattenCatalog().length, ROLES.length * frontend.size);
  assert.equal(permissionKey("ops", "/api/v1/files", "GET"), "ops|/api/v1/files|GET");
  assert.ok(PERMISSION_ACTIONS.includes("PUT"), "阶段 8 新增 PUT 动作未列入白名单");
  assert.equal(validateCatalogShape([
    { object: "/api/v1/files", group: "files", actions: ["GET"] },
    { object: "/api/v1/files", group: "files", actions: ["GET"] }
  ]), false, "重复权限点必须被拒绝");
});

test("G15-09 服务端授权边界、审计查询隔离与自锁保护", () => {
  // 所有新增端点都必须挂 permitted()，不能靠前端隐藏。
  const newObjects = ["/api/v1/roles", "/api/v1/permission-catalog", "/api/v1/audit-logs"];
  for (const object of newObjects) {
    assert.ok(appGo.includes(`permitted("${object}"`), `${object} 未挂 permitted()`);
  }
  for (const key of ["/api/v1/users|PUT", "/api/v1/authz/roles|PUT", "/api/v1/authz/permissions|PUT"]) {
    assert.ok(backend.has(key), `缺少阶段 8 权限点: ${key}`);
  }
  assert.match(rbacGo, /WHERE tenant_id = \$1::uuid/, "审计查询缺少租户隔离");
  assert.match(adminGo, /func \(h \*AdminHandler\) claims\(/, "设置处理器缺少认证声明校验");
  assert.match(adminGo, /writeAdminError/, "设置错误未统一映射");
  assert.match(adminGo, /http\.StatusNotFound/, "跨租户与不存在必须统一返回 404");
  assert.match(spec, /前端隐藏|服务端强制授权/, "规范未声明前端隐藏不是授权");
});

test("G15-10 G15 已接入 CI、Makefile、阶段门禁与文档索引", () => {
  assert.match(workflow, /admin-rbac\.test\.mjs/, "CI 未运行 G15");
  assert.match(gatesDoc, /## G15/, "阶段门禁规范未登记 G15");
  // 编号上限从阶段门禁规范动态推导：后续新增 G17+ 不应要求回改历史门禁。
  const highestGate = Math.max(
    ...[...gatesDoc.matchAll(/^## (G\d+)\b/gm)].map((m) => Number(m[1].slice(1)))
  );
  assert.ok(highestGate >= 15, "阶段门禁规范未登记 G15 章节");
  assert.match(docIndex, new RegExp(`G1～G${highestGate}\\b`), "文档索引未更新门禁编号范围");
  assert.match(docIndex, /用户角色功能设置与数据库规范/, "文档索引未登记新规范");
  assert.match(spec, /G15/, "新规范未声明验证门禁");
  assert.match(spec, /不打开浏览器/, "新规范缺少证据边界声明");
  assert.match(spec, /NOT VALID/, "新规范未说明历史数据兼容约束");
});
