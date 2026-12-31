// G16 用户主体类型与用户扩展能力门禁（阶段 9）。
//
// 锁死五条底线：
//   ① 平台用户与其它类型用户共用 users 表，subject_type 只是分类维度，角色不描述「是谁」；
//   ② TOTP 密钥 / 恢复码 / 第三方令牌绝不明文入库，视图与审计全部脱敏；
//   ③ 谷歌验证码生命周期（生成 / 首次验证 / 验证 / 开关 / 重置）与登录二步真实落地；
//   ④ 每个设置变更事务化并同事务写审计；权限清单五处同源；
//   ⑤ 前端把每个设置都体现出来，且只调用后端登记过的真实接口。
//
// 真实执行：用 Node crypto 独立计算 RFC 6238 的 SHA1 测试向量，与 Go 源码常量互证；
//           运行时解析 app.go / SQL / 前端清单 / bootstrap 做集合运算；import 零依赖模块。
// 边界：不连接数据库、不打开浏览器、不证明 SQL 在 PostgreSQL 18.7 上执行成功；
//       SQL 实跑、CRUD 冒烟与浏览器回归由上线综合测试报告提供证据。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { readFile, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PERMISSION_CATALOG, ROLES, flattenCatalog, validateCatalogShape } from "../../web/src/config/permission-catalog.js";
import { TEXT_CATALOG } from "../../web/src/i18n/text-catalog.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

const [
  totpGo, storeGo, totpTest, storeTest, extHandlerGo, challengeGo, loginGo,
  appGo, bootstrapGo, sql0016, sql0017, sql0018, sql0019, sql0014, sql0023, sql0024,
  sql0026, sql0027, sql0031, sql0032, sql0033, sql0034, sql0035, sql0037,
  extVue, usersVue, loginVue, authStore, catalogJs, workflow, makefile,
  gatesDoc, docIndex, readme, spec, openapiGate, adminRbacGate
] = await Promise.all([
  read("internal/userx/totp.go"),
  read("internal/userx/store.go"),
  read("internal/userx/totp_test.go"),
  read("internal/userx/store_test.go"),
  read("internal/api/user_extension.go"),
  read("internal/api/mfa_challenge.go"),
  (await read("internal/api/login.go")) + "\n" + (await read("internal/api/login_flow.go")),
  await appSources(),
  read("internal/bootstrap/bootstrap.go"),
  read("deploy/migrations/0016_admin_configurable.sql"),
  read("deploy/migrations/0017_admin_policy_baseline.sql"),
  read("deploy/migrations/0018_user_extensions.sql"),
  read("deploy/migrations/0019_user_extension_policy_baseline.sql"),
  read("deploy/migrations/0014_role_policies.sql"),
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
  read("web/src/components/UserExtensionSettings.vue"),
  read("web/src/views/Users.vue"),
  read("web/src/views/Login.vue"),
  read("web/src/stores/auth.js"),
  read("web/src/config/permission-catalog.js"),
  read(".github/workflows/quality.yml"),
  read("Makefile"),
  read("docs/standards/阶段门禁.md"),
  read("docs/README.md"),
  read("README.md"),
  read("docs/standards/用户主体类型与扩展能力规范.md"),
  read("tests/gates/openapi.test.mjs"),
  read("tests/gates/admin-rbac.test.mjs")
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
  return new Set(PERMISSION_CATALOG.flatMap((entry) =>
    entry.actions.map((action) => `${entry.object}|${action}`)));
}

function catalogSQLSet() {
  const result = new Set();
  for (const source of [sql0016, sql0018, sql0023, sql0024, sql0026, sql0027, sql0031, sql0032, sql0033, sql0034, sql0035, sql0037]) {
    for (const block of source.matchAll(/INSERT INTO permission_catalog[\s\S]*?VALUES([\s\S]*?)ON CONFLICT/g)) {
      for (const m of block[1].matchAll(/\(\s*'(\/api\/v1\/[^']+)'\s*,\s*'([A-Z]+)'/g)) {
        result.add(`${m[1]}|${m[2]}`);
      }
    }
  }
  return result;
}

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

/** 用 Node crypto 独立实现 RFC 4226/6238 SHA1，验证 Go 侧常量与算法约定。 */
function hotpSHA1(key, counter, digits) {
  const buf = Buffer.alloc(8);
  buf.writeBigUInt64BE(BigInt(counter));
  const mac = createHmac("sha1", key).update(buf).digest();
  const offset = mac[mac.length - 1] & 0x0f;
  const value = mac.readUInt32BE(offset) & 0x7fffffff;
  return String(value % (10 ** digits)).padStart(digits, "0");
}

test("G16-01 用户主体模型：平台用户与其它类型用户统一归用户管理", () => {
  for (const type of ["platform", "agent", "customer", "downstream"]) {
    assert.match(sql0018, new RegExp(`'${type}'`), `users.subject_type 缺少 ${type}`);
    assert.match(storeGo, new RegExp(`Name: "${type}"`), `SubjectTypes 缺少 ${type}`);
  }
  assert.match(sql0018, /CHECK \(subject_type IN \('platform', 'agent', 'customer', 'downstream'\)\)/,
    "主体类型必须由数据库 CHECK 约束锁死");
  assert.match(spec, /平台用户/, "规范未声明平台用户定义");
  assert.match(spec, /代理.*客户.*下游/, "规范未声明其它类型用户");
  assert.match(spec, /统统归用户管理|共用 users 表/, "规范未声明统一用户管理");
  assert.match(storeGo, /共用 users 表|同一张 users 表/, "数据层未声明同一用户实体");
  // 管理员 / 财务 / 营运 / 操作员是平台用户的「角色」，不是用户类型。
  for (const role of ["finance", "operations", "operator"]) {
    assert.match(sql0018, new RegExp(`'${role}',\\s+'[^']+'`), `缺少平台角色回填: ${role}`);
  }
  assert.ok(!/subject_type IN \([^)]*'admin'/.test(sql0018), "禁止把角色名当成主体类型");
  assert.match(storeGo, /PlatformRoles/, "缺少平台角色说明");
  assert.match(extVue, /平台用户、代理、客户、下游/, "前端未体现领域约定");
  assert.match(usersVue, /subject_type/, "用户列表未体现主体类型");
});

test("G16-02 0018 纯 additive、0019 幂等补基线，已应用迁移不改写", () => {
  assert.match(sql0018, /^BEGIN;/m, "0018 缺少事务边界");
  assert.match(sql0018, /^COMMIT;/m, "0018 缺少提交");
  assert.match(sql0019, /^BEGIN;[\s\S]*^COMMIT;/m, "0019 缺少事务边界");
  const forbidden = [
    /DROP\s+TABLE/i, /TRUNCATE/i, /DROP\s+COLUMN/i,
    /ALTER\s+TABLE\s+\w+\s+DROP\s+CONSTRAINT(?!\s+IF\s+EXISTS)/i,
    /DELETE\s+FROM\s+(users|audit_logs|casbin_rule|tenants)/i
  ];
  for (const pattern of forbidden) {
    assert.ok(!pattern.test(sql0018), `0018 含破坏性语句: ${pattern}`);
    assert.ok(!pattern.test(sql0019), `0019 含破坏性语句: ${pattern}`);
  }
  assert.match(sql0018, /ON CONFLICT \(object, action\) DO NOTHING/, "新权限点回填必须幂等");
  assert.match(sql0019, /ON CONFLICT DO NOTHING/, "基线补齐不得覆盖管理员自定义调整");
  assert.match(sql0019, /SELECT\s+'p',\s*'admin'/, "0019 必须只为 admin 补基线");
  assert.match(sql0019, /permission_catalog/, "基线只允许登记过的功能点");
  assert.ok((sql0018.match(/NOT VALID/g) || []).length >= 3, "新增约束须兼容历史数据");
});

test("G16-03 表、字段、约束、索引、事件与视图全部补齐", () => {
  for (const table of ["user_mfa", "external_identity_providers", "user_external_identities"]) {
    assert.match(sql0018, new RegExp(`CREATE TABLE IF NOT EXISTS ${table}`), `缺少表: ${table}`);
  }
  for (const column of ["subject_type", "parent_user_id", "external_ref", "profile"]) {
    assert.match(sql0018, new RegExp(`ALTER TABLE users ADD COLUMN IF NOT EXISTS ${column}\\b`),
      `users 缺少扩展字段: ${column}`);
  }
  for (const name of [
    "users_subject_type_check", "users_parent_user_fk", "users_profile_check",
    "user_mfa_enabled_check", "user_mfa_recovery_check",
    "external_providers_unique", "external_providers_protocol_check",
    "user_external_provider_fk", "user_external_tenant_provider_uid_uniq",
    "user_external_status_check"
  ]) {
    assert.ok(sql0018.includes(name), `缺少约束或唯一索引: ${name}`);
  }
  for (const name of [
    "users_tenant_subject_created_idx", "users_tenant_parent_idx",
    "users_tenant_external_ref_idx", "users_profile_gin_idx",
    "user_mfa_tenant_user_uniq", "user_mfa_tenant_enabled_idx",
    "user_external_tenant_user_idx", "user_external_tenant_provider_time_idx"
  ]) {
    assert.ok(sql0018.includes(name), `缺少索引: ${name}`);
  }
  assert.match(sql0018, /CREATE TRIGGER %I BEFORE UPDATE/, "新表未挂载 updated_at 触发器");
  assert.match(sql0018, /'user_mfa', 'external_identity_providers', 'user_external_identities'/,
    "触发器清单未覆盖全部新表");
  for (const view of ["v_user_extensions", "v_user_mfa_status", "v_user_external_identities"]) {
    assert.match(sql0018, new RegExp(`CREATE OR REPLACE VIEW ${view}\\b`), `缺少脱敏视图: ${view}`);
  }
  const mfaView = sql0018.split("CREATE OR REPLACE VIEW v_user_mfa_status AS")[1]
    ?.split("CREATE OR REPLACE VIEW")[0] || "";
  // 视图允许把「是否存在待绑定密钥」投影成布尔列，但不得把密文列本身或
  // 密钥/票据别名输出。按输出别名与直接投影列判定，避免把 IS NOT NULL 误判为泄露。
  const viewAliases = [...mfaView.matchAll(/\bAS\s+(\w+)/gi)].map((m) => m[1]);
  assert.ok(!viewAliases.some((alias) =>
    /(_enc$|challenge_jti|secret_enc|access_token|refresh_token|^totp_secret$|^pending_secret$)/i.test(alias)),
  "MFA 视图不得输出密钥、票据或令牌别名");
  assert.ok(!/^\s*(totp_secret_enc|pending_secret_enc|last_challenge_jti)\s*(,|$)/im.test(mfaView),
    "MFA 视图不得直接投影密钥密文列或票据标识");
  assert.match(mfaView, /\(pending_secret_enc IS NOT NULL\) AS has_pending/,
    "待绑定状态必须只以布尔派生列体现");
  assert.match(mfaView, /COALESCE\(totp_secret_enc[\s\S]*?AS has_secret/,
    "必须显式暴露密钥材料存在性以支持关闭后重新开启");
  const identityView = (sql0018.split("CREATE OR REPLACE VIEW v_user_external_identities AS")[1] || "")
    .split("COMMIT;")[0];
  assert.ok(!/\baccess_token\b|\brefresh_token\b|\bclient_secret\b/i.test(identityView),
    "外部身份视图不得暴露令牌");
});

test("G16-04 RFC 6238 真实向量与 Go 侧算法约定一致", () => {
  const key = Buffer.from("12345678901234567890", "ascii");
  const vectors = [
    [59, "94287082"], [1111111109, "07081804"], [1111111111, "14050471"],
    [1234567890, "89005924"], [2000000000, "69279037"], [20000000000, "65353130"]
  ];
  for (const [unix, want] of vectors) {
    assert.equal(hotpSHA1(key, Math.floor(unix / 30), 8), want, `RFC 向量 T=${unix} 不一致`);
  }
  assert.match(totpGo, /TOTPPeriodSeconds int64 = 30/, "时间步必须为 30 秒");
  assert.match(totpGo, /TOTPDigits = 6/, "验证码必须为 6 位");
  assert.match(totpGo, /hmac\.New\(sha1\.New, key\)/, "必须使用 HMAC-SHA1");
  assert.match(totpGo, /subtle\.ConstantTimeCompare/, "验证码比较必须常量时间");
  assert.match(totpGo, /base32\.StdEncoding\.WithPadding\(base32\.NoPadding\)/, "密钥必须无填充 Base32");
  assert.match(totpGo, /TOTPSkewSteps int64 = 1/, "必须容忍前后各一个时间步");
  assert.match(totpTest, /TestRFC6238SHA1Vectors/, "Go 单测缺少 RFC 6238 向量");
  assert.match(totpTest, /94287082/, "Go 单测未登记标准向量");
  assert.ok(TEXT_CATALOG.en["6 位数字"], "界面文案缺少 6 位验证码译文");
});

test("G16-05 密钥、恢复码与第三方凭据全部脱敏", () => {
  assert.match(totpGo, /aes\.NewCipher/, "TOTP 密钥必须使用 AES 加密");
  assert.match(totpGo, /cipher\.NewGCM/, "必须使用 AEAD（GCM）而非裸 CBC");
  assert.match(totpGo, /aggrelay-user-mfa-secret-v1/, "密钥派生必须与 JWT 主密钥做域分隔");
  assert.match(totpGo, /sha256\.Sum256\(\[\]byte\("aggrelay-recovery-v1\|/, "恢复码必须摘要化");
  assert.match(storeGo, /AES-256-GCM 密文|密钥密文不完整/, "存储层未声明密钥脱敏");
  assert.match(sql0018, /totp_secret_enc BYTEA/, "数据库不得保存明文密钥列");
  assert.match(sql0018, /credential_ref/, "第三方令牌只能保存密钥引用");
  assert.match(sql0018, /client_secret \/ access_token 由环境变量或/, "目录必须声明秘密不入库");
  // 审计快照只记录状态，不写密钥、恢复码明文或第三方资料。
  assert.ok((storeGo.match(/insertChangeTx\(/g) || []).length >= 10,
    "每个设置变更都必须在同事务写审计");
  for (const action of ["generate_totp", "confirm_totp", "verify_totp", "set_enabled", "reset_totp"]) {
    assert.ok(extHandlerGo.includes(action), `审计动作未登记: ${action}`);
  }
  assert.match(storeGo, /审计绝不写入密钥、恢复码或其摘要/, "生成接口必须显式声明脱敏");
  assert.match(extHandlerGo, /Cache-Control", "no-store, no-cache/, "生成响应必须禁止缓存");
  assert.match(totpTest, /TestSecretCipherRoundTripAndTamper/, "加密器缺少往返与篡改测试");
});

test("G16-06 登录二步：密码正确不提前签发令牌，票据一次性消费", () => {
  assert.match(loginGo, /func \(h \*LoginHandler\) WithMFA\(/, "登录处理器缺少可选 MFA 注入");
  assert.match(loginGo, /mfaRequiredResponse/, "缺少 202 挑战响应结构");
  assert.match(loginGo, /http\.StatusAccepted/, "MFA 必须返回 202 而非直接 200");
  assert.match(loginGo, /MFARequired:\s+true/, "缺少 mfa_required 标志");
  assert.match(loginGo, /不签发访问令牌/, "必须声明不提前签发令牌");
  assert.match(challengeGo, /func \(h \*MFAChallengeHandler\) ServeHTTP/, "缺少挑战端点");
  assert.match(challengeGo, /tickets\.Parse/, "挑战端点必须校验票据签名与有效期");
  assert.match(appGo, /Path: "\/api\/v1\/auth\/mfa\/challenge"/, "挑战端点未注册");
  assert.match(openapiGate, /post \/api\/v1\/auth\/mfa\/challenge/, "OpenAPI 门禁未登记公开挑战端点");
  assert.match(totpGo, /ChallengeTTL = 5 \* time.Minute/, "票据有效期不得超过 5 分钟");
  assert.match(storeGo, /row\.challengeJTI == jti/, "票据 jti 必须一次性消费");
  assert.match(storeGo, /outcome\.step <= row\.lastLoginStep/, "TOTP 时间步必须防重放");
  assert.match(storeTest, /TestVerifyLoginMFARejectsReusedChallenge/, "缺少票据重放单测");
  assert.match(authStore, /mfa_required/, "前端登录状态未处理挑战响应");
  assert.match(authStore, /只有拿到真实访问令牌才写入会话/, "MFA 202 响应不得写入 token");
  assert.match(loginVue, /submitMFA|loginWithMFA/, "登录页缺少二步表单");
});

test("G16-07 权限清单五处同源，新增端点全部经服务端授权", () => {
  const backend = backendPermissionSet();
  const frontend = frontendPermissionSet();
  assert.equal(validateCatalogShape(), true);
  assert.deepEqual([...frontend].sort(), [...backend].sort(), "前端清单与真实路由不一致");
  assert.deepEqual([...catalogSQLSet()].sort(), [...backend].sort(), "迁移回填与真实路由不一致");
  assert.deepEqual([...bootstrapPermissionSet()].sort(), [...backend].sort(),
    "bootstrap 默认权限与真实路由不一致");
  const baseline = baselinePolicySet();
  for (const key of backend) {
    assert.ok(baseline.has(key), `admin 策略基线缺少: ${key}`);
  }
  const newObjects = [
    "/api/v1/user-extensions", "/api/v1/user-mfa", "/api/v1/user-external-identities"
  ];
  for (const object of newObjects) {
    assert.ok(appGo.includes(`permitted("${object}"`), `${object} 未挂 permitted()`);
    assert.ok(PERMISSION_CATALOG.some((e) => e.object === object), `前端清单缺少 ${object}`);
    assert.ok(sql0018.includes(object), `0018 回填缺少 ${object}`);
    assert.ok(sql0019.includes(object), `0019 基线缺少 ${object}`);
    assert.ok(bootstrapGo.includes(object), `bootstrap 缺少 ${object}`);
  }
  assert.ok(appGo.includes('permitted("/api/v1/user-security"'), "user-security 未挂 permitted()");
  assert.ok(sql0024.includes("/api/v1/user-security"), "0024 缺少 user-security");
  assert.ok(bootstrapGo.includes("/api/v1/user-security"), "bootstrap 缺少 user-security");
  assert.match(adminRbacGate, /sql0018/, "G15 门禁未纳入 0018 回填");
  assert.match(adminRbacGate, /sql0019/, "G15 门禁未纳入 0019 基线");
  assert.equal(flattenCatalog().length, ROLES.length * frontend.size);
});

test("G16-08 前端把每个设置都体现出来，只调用真实接口", () => {
  for (const key of [
    "subject_type", "parent_user_id", "external_ref", "profile",
    "active_identity_count", "mfa_enabled"
  ]) {
    assert.ok(extVue.includes(key), `扩展设置页缺少字段: ${key}`);
  }
  for (const key of [
    "enabled", "has_secret", "has_pending", "confirmed_at", "last_verified_at",
    "recovery_codes_remaining", "failed_attempts",
    "secret", "provisioning_uri", "recovery_codes"
  ]) {
    assert.ok(extVue.includes(key), `谷歌验证码设置缺少字段: ${key}`);
  }
  for (const key of [
    "provider", "provider_user_id", "provider_username", "email",
    "display_name", "avatar_url", "scopes", "credential_ref", "status"
  ]) {
    assert.ok(extVue.includes(key), `第三方账号设置缺少字段: ${key}`);
  }
  for (const endpoint of [
    "/api/v1/user-extensions/catalog", "/extensions", "/mfa", "/mfa/totp",
    "/mfa/totp/confirm", "/mfa/totp/verify", "/external-identities"
  ]) {
    assert.ok(extVue.includes(endpoint), `前端未调用真实接口: ${endpoint}`);
  }
  assert.match(extVue, /v-permission=/, "设置按钮必须按服务端权限点显隐");
  assert.match(usersVue, /UserExtensionSettings/, "用户详情未挂载扩展设置组件");
  assert.match(usersVue, /subjectFilter/, "用户列表缺少主体类型筛选");
  assert.match(loginVue, /mfaChallenge/, "登录页缺少二步状态");
  for (const key of [
    "需要二次验证", "用户扩展设置", "全部主体类型", "平台用户", "代理", "客户", "下游"
  ]) {
    assert.ok(TEXT_CATALOG.en[key], `文案目录缺少译文: ${key}`);
  }
});

test("G16-09 每个设置变更事务化并同事务写审计，失败整体回滚", () => {
  const writeMethods = [
    "SetExtensions", "GenerateTOTP", "ConfirmTOTP", "VerifyMFA",
    "SetMFAEnabled", "ResetMFA", "VerifyLoginMFA",
    "CreateExternalIdentity", "UpdateExternalIdentity", "DeleteExternalIdentity"
  ];
  for (const name of writeMethods) {
    const block = storeGo.split(`func (s *Store) ${name}(`)[1];
    assert.ok(block, `缺少写方法: ${name}`);
    const head = block.split("\nfunc (s *Store)")[0];
    assert.match(head, /BeginTx\(/, `${name} 未开启事务`);
    assert.match(head, /tx\.Commit\(\)|return tx\.Commit\(\)/, `${name} 未提交事务`);
    assert.match(head, /defer func\(\) \{ _ = tx\.Rollback\(\) \}\(\)/, `${name} 缺少失败回滚`);
    // VerifyLoginMFA 是登录校验而非设置变更，不写设置审计。
    if (name !== "VerifyLoginMFA") {
      assert.match(head, /insertChangeTx\(/, `${name} 未在事务内写审计`);
    }
  }
  assert.match(storeTest, /TestSetExtensionsRollsBackOnAuditFailure/, "缺少审计失败回滚单测");
  assert.match(storeGo, /assertUserInTx/, "跨租户与不存在用户必须在事务内校验");
  assert.match(storeGo, /providerEnabled/, "第三方绑定前必须校验平台目录");
  assert.match(extHandlerGo, /parseUserPathID|parseIdentityPathID/, "路径参数必须校验 UUID");
  assert.match(extHandlerGo, /invalid_mfa_code/, "验证码失败必须返回专用错误码");
});

test("G16-10 G16 已接入 CI、Makefile、阶段门禁、文档索引与 README", async () => {
  assert.match(workflow, /user-extensions\.test\.mjs/, "CI 未运行 G16");
  assert.match(makefile, /tests\/gates\/\*\.test\.mjs/, "Makefile 通配未覆盖 G16");
  assert.match(gatesDoc, /## G16/, "阶段门禁规范未登记 G16");
  // 编号上限从阶段门禁规范动态推导：后续新增 G17+ 不应要求回改历史门禁。
  const highestGate = Math.max(
    ...[...gatesDoc.matchAll(/^## (G\d+)\b/gm)].map((m) => Number(m[1].slice(1)))
  );
  assert.ok(highestGate >= 16, "阶段门禁规范未登记 G16 章节");
  assert.match(docIndex, new RegExp(`G1～G${highestGate}\\b`), "文档索引未更新门禁编号范围");
  assert.match(docIndex, /用户主体类型与扩展能力规范/, "文档索引未登记新规范");
  assert.match(readme, new RegExp(`G1～G${highestGate}\\b`), "README 未同步门禁编号");
  assert.match(spec, /G16/, "新规范未声明验证门禁");
  assert.match(spec, /不打开浏览器/, "新规范缺少证据边界声明");
  assert.match(spec, /二维码|QR/, "新规范须说明二维码呈现边界");
  assert.match(catalogJs, /CATALOG_SOURCE/, "权限清单动态来源不得回退");
  assert.ok(await exists("docs/reports/verification/20261207-用户扩展能力综合验证.md"),
    "缺少阶段 9 综合验证报告");
  assert.ok(await exists("internal/api/user_extension_test.go"), "缺少用户扩展请求校验单测");
});
