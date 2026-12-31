// G14 管理后台信息架构与权限管理 UI 门禁。
// 校验 Phase 1 纯前端改造：导航单一注册表、403 解释页、按钮级权限指令、
// 权限清单与后端 permitted() 同源、权限矩阵与用户页可操作化、命令面板、语义键全覆盖。
// 两类真实执行：① import 零依赖的导航/权限注册表并调用其纯函数；
//               ② 解析 internal/app/app.go 的 permitted() 集合与前端清单做双向比对。
// 边界：不打开浏览器、不登录真实账号、不调用真实 API，不证明服务端授权正确或真实渲染效果。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile, readdir, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  NAV_GROUPS, NAV_ITEMS, navigationGroups, findNavItem, isNavVisible,
  coreNavItems, visibleExtensionItems
} from "../../web/src/config/navigation.js";
import {
  PERMISSION_CATALOG, PERMISSION_ACTIONS, ROLES,
  flattenCatalog, validateCatalogShape, permissionKey
} from "../../web/src/config/permission-catalog.js";
import { TEXT_CATALOG } from "../../web/src/i18n/text-catalog.js";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

/** 收集前端源码；排除依赖、产物与 i18n 目录数据源（后者是定义而非引用）。 */
async function collectSources(directory) {
  const entries = await readdir(path.join(root, directory), { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const relative = `${directory}/${entry.name}`;
    if (entry.isDirectory()) {
      if (["node_modules", "dist", "shots", "i18n"].includes(entry.name)) continue;
      files.push(...await collectSources(relative));
    } else if (/\.(?:js|mjs|cjs|vue)$/.test(entry.name)) files.push(relative);
  }
  return files;
}

const sources = await collectSources("web/src");
const sourceText = new Map();
for (const relative of sources) sourceText.set(relative, await read(relative));
const get = (relative) => sourceText.get(relative) || "";

const web = {
  nav: get("web/src/config/navigation.js"),
  catalog: get("web/src/config/permission-catalog.js"),
  router: get("web/src/router/index.js"),
  layout: get("web/src/layouts/MainLayout.vue"),
  palette: get("web/src/components/CommandPalette.vue"),
  forbidden: get("web/src/views/Forbidden.vue"),
  users: get("web/src/views/Users.vue"),
  permissions: get("web/src/views/Permissions.vue"),
  directive: get("web/src/directives/permission.js"),
  main: get("web/src/main.js"),
  i18n: await read("web/src/i18n/index.js"),
  request: get("web/src/utils/request.js")
};
const appGo = await appSources();
const authzGo = await read("internal/authz/authz.go");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");
const docIndex = await read("docs/README.md");
const makefile = await read("Makefile");

/** 从 Go 源码提取 permitted(object, http.MethodXxx, ...) 的 (object, ACTION) 去重集合。 */
function backendPermissionSet() {
  const methods = { Get: "GET", Post: "POST", Put: "PUT", Delete: "DELETE", Patch: "PATCH" };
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

/** 从源码文本提取内置消息目录（与 G7/G8 同一手段，不依赖 node_modules）。 */
function semanticKeys() {
  const literal = web.i18n.match(/const messages = (\{[\s\S]*?\n\})/);
  assert.ok(literal, "缺少语义键目录");
  const catalog = Function(`return ${literal[1]}`)();
  return catalog;
}

test("G14-01 导航单一注册表：结构完整、分组有序、菜单/路由共用", () => {
  assert.ok(NAV_ITEMS.length >= 6, `导航项过少: ${NAV_ITEMS.length}`);
  assert.ok(NAV_GROUPS.length >= 3, "缺少导航分组");
  const paths = new Set();
  const orders = new Set();
  const groupKeys = new Set(NAV_GROUPS.map((group) => group.key));
  for (const item of NAV_ITEMS) {
    assert.match(item.path, /^\/[a-z0-9-]+$/, `非法导航路径: ${item.path}`);
    assert.ok(!paths.has(item.path), `导航路径重复: ${item.path}`);
    paths.add(item.path);
    assert.ok(!orders.has(item.order), `导航 order 重复: ${item.order}`);
    orders.add(item.order);
    assert.ok(item.labelKey && item.icon && item.component, `导航项字段缺失: ${item.path}`);
    assert.ok(groupKeys.has(item.group), `导航项引用了不存在的分组: ${item.group}`);
    if (item.permission) {
      assert.ok(item.permission.object.startsWith("/api/v1/"), `权限对象非法: ${item.path}`);
      assert.ok(PERMISSION_ACTIONS.includes(item.permission.action), `权限动作非法: ${item.path}`);
      assert.ok(frontendPermissionSet().has(`${item.permission.object}|${item.permission.action}`),
        `导航权限点不在权限清单内: ${item.path}`);
    }
  }

  const groups = navigationGroups();
  assert.equal(groups.reduce((sum, group) => sum + group.items.length, 0), NAV_ITEMS.length);
  for (let i = 1; i < groups.length; i++) assert.ok(groups[i - 1].order < groups[i].order, "分组顺序错乱");
  for (const group of groups) {
    for (let i = 1; i < group.items.length; i++) {
      assert.ok(group.items[i - 1].order < group.items[i].order, `${group.key} 菜单顺序错乱`);
    }
  }
  assert.equal(navigationGroups([]).length, 0, "无可见项时不得渲染空分组");
  assert.equal(findNavItem("/users")?.permission.action, "GET");
  assert.equal(findNavItem("/not-exist"), null);

  // isNavVisible：无权隐藏、有权显示、无权限点恒显示。
  const guarded = findNavItem("/users");
  const plain = findNavItem("/dashboard");
  assert.equal(isNavVisible(guarded, () => false), false);
  assert.equal(isNavVisible(guarded, () => true), true);
  assert.equal(isNavVisible(plain, () => false), true);

  // 扩展菜单默认标记 extension，母版核心菜单不得混入；无权时扩展列表为空。
  const extensions = NAV_ITEMS.filter((item) => item.extension);
  assert.ok(extensions.length >= 5, "扩展菜单项不足");
  for (const item of extensions) {
    assert.equal(item.group, "groupExtension", `扩展项分组错误: ${item.path}`);
    assert.ok(item.permission, `扩展项必须挂权限: ${item.path}`);
  }
  assert.ok(coreNavItems().every((item) => !item.extension), "coreNavItems 混入了扩展项");
  assert.equal(visibleExtensionItems(() => false).length, 0, "无权时仍暴露扩展菜单");
  assert.equal(visibleExtensionItems(() => true).length, extensions.length);

  // 控制台不得在无权限时盲打扩展 API；扩展分组空列表时侧栏不渲染。
  const dashboard = get("web/src/views/Dashboard.vue");
  assert.match(dashboard, /canFiles|auth\.can\('\/api\/v1\/files'/, "控制台未按权限门控文件统计");
  assert.match(dashboard, /canTasks|auth\.can\('\/api\/v1\/tasks'/, "控制台未按权限门控任务统计");
  assert.match(appGo, /Register\("system\.ping"/, "开放 API 未注册 system.ping");
  assert.match(appGo, /Register\("system\.version"/, "开放 API 未注册 system.version");
  assert.match(appGo, /idempotencyStore\.DeleteExpired/, "Scheduler 未接到幂等清理");
  assert.match(appGo, /securityRecorder\.DeleteBefore/, "Scheduler 未接到安全事件清理");
  assert.match(appGo, /scheduler\.NewWorker/, "未启动 Scheduler 轮询 Worker");

  // 单一数据源：路由与布局都从注册表派生，不得再手写一份菜单数组。
  assert.match(web.router, /NAV_ITEMS\.map/, "路由未由导航注册表生成");
  assert.match(web.router, /VIEW_LOADERS\[item\.component\]/, "组件映射未与注册表对齐");
  assert.match(web.router, /permission:\s*item\.permission/, "路由守卫权限点未取自注册表");
  assert.match(web.layout, /navigationGroups\(\)/, "布局菜单未由导航注册表生成");
  assert.match(web.layout, /isNavVisible\(/, "布局未按权限过滤菜单");
  assert.ok(!/const menuItems\s*=|menuItems\s*=\s*computed/.test(web.layout),
    "禁止回归为主布局内硬编码菜单数组");
});

test("G14-02 无权访问给出 403 解释页，禁止静默重定向", async () => {
  assert.match(web.router, /path:\s*'\/403'/, "缺少 403 路由");
  assert.match(web.router, /return \{ path: '\/403'/, "权限不足未跳转到 403");
  assert.match(web.router, /from:\s*to\.fullPath/, "403 缺少来源路径");
  assert.match(web.router, /object:\s*need\.object/, "403 缺少所需权限对象");
  assert.match(web.router, /action:\s*need\.action/, "403 缺少所需权限动作");
  assert.ok(!/auth\.can\([^)]*\)\s*\)\s*\{\s*return \{ path: '\/dashboard' \}/.test(web.router),
    "禁止把权限不足静默弹回控制台");
  assert.ok(await exists("web/src/views/Forbidden.vue"), "缺少 403 页面");
  assert.match(web.forbidden, /requiredPermission/, "403 未展示所需权限点");
  assert.match(web.forbidden, /fromPath/, "403 未展示来源路径");
  // 403 是顶层 public 路由：必须显式刷新权限，单纯 reload 不会挂载主布局。
  assert.match(web.forbidden, /auth\.refreshMe\(\)/, "刷新按钮必须重新拉取 /auth/me");
  assert.match(web.forbidden, /router\.push\(from\)/, "刷新后应回到来源路径让守卫重新判定");
});

test("G14-03 按钮级权限指令：注册、未加载不隐藏、随权限更新、卸载注销", () => {
  assert.match(web.main, /app\.directive\('permission',\s*permissionDirective\)/, "未全局注册 v-permission");
  assert.match(web.directive, /useAuthStore/, "指令未读取权限状态");
  assert.match(web.directive, /permissions === null/, "权限未加载时必须交后端兜底，禁止误隐藏");
  assert.match(web.directive, /watch\(\(\) => auth\.permissions/, "权限加载后未重新求值");
  assert.match(web.directive, /unmounted\(/, "缺少卸载清理");
  assert.match(web.directive, /__stopPermissionWatch/, "watcher 未被显式注销");
  assert.match(web.directive, /aria-hidden/, "隐藏时未同步无障碍属性");
  assert.match(web.users, /v-permission=/, "用户页未使用统一按钮级权限指令");
  assert.match(web.permissions, /v-permission=/, "权限页未使用统一按钮级权限指令");
  assert.match(appGo, /permitted\("/, "服务端授权边界不得被前端隐藏替代");

  // /auth/me 异常结构（代理返回 HTML / 网关错误页）不得清空既有权限，
  // 否则所有受保护菜单与写入口会凭空消失，而服务端其实仍会授权。
  const authStore = get("web/src/stores/auth.js");
  assert.match(authStore, /typeof me !== 'object'/, "applyMe 缺少载荷形状校验");
  assert.match(authStore, /if \(Array\.isArray\(me\.permissions\)\) permissions\.value = me\.permissions/,
    "权限字段缺失时不得清空已有权限");
  assert.match(authStore, /!Array\.isArray\(me\.roles\) \|\| !Array\.isArray\(me\.permissions\)/,
    "refreshMe 必须拒绝形状不合法的响应");
});

test("G14-04 权限清单与后端 permitted() 双向同源（真实解析 Go 源码）", () => {
  const backend = backendPermissionSet();
  const frontend = frontendPermissionSet();
  assert.ok(backend.size >= 18, `后端权限点解析过少: ${backend.size}`);
  assert.equal(frontend.size, PERMISSION_CATALOG.reduce((n, e) => n + e.actions.length, 0));
  for (const key of backend) {
    assert.ok(frontend.has(key), `后端存在但前端清单缺少权限点: ${key}`);
  }
  for (const key of frontend) {
    assert.ok(backend.has(key), `前端清单存在但后端路由表中不存在的幽灵权限点: ${key}`);
  }
  assert.ok(!frontend.has("/metrics|GET"), "Prometheus 端点不经过 permitted()，不得列入清单");

  // 角色集合与 authz.BuiltinRoles 七角色保持一致（不含历史 member/viewer）。
  const builtinBlock = authzGo.match(/func BuiltinRoles\(\)[\s\S]*?return \[\]string\{([\s\S]*?)\}/);
  assert.ok(builtinBlock, "缺少 BuiltinRoles");
  const goRoles = [...builtinBlock[1].matchAll(/Role(?:Admin|Manager|Finance|Operations|Operator|Agent|Customer)/g)]
    .map((m) => {
      const constMatch = authzGo.match(new RegExp(`${m[0]}\\s*=\\s*"([a-z]+)"`));
      return constMatch ? constMatch[1] : null;
    })
    .filter(Boolean)
    .sort();
  assert.deepEqual([...ROLES].sort(), goRoles, "前端角色与后端 BuiltinRoles 不一致");

  // 清单自身校验函数真实执行：合法表通过，缺字段 / 非法动作 / 重复组合被拒绝。
  assert.equal(validateCatalogShape(), true);
  assert.equal(validateCatalogShape([{ object: "api/v1/files", group: "files", actions: ["GET"] }]), false);
  assert.equal(validateCatalogShape([{ object: "/api/v1/files", group: "files", actions: ["PATCH"] }]), false);
  assert.equal(validateCatalogShape([
    { object: "/api/v1/files", group: "files", actions: ["GET"] },
    { object: "/api/v1/files", group: "files", actions: ["GET"] }
  ]), false);
  assert.equal(permissionKey("admin", "/api/v1/files", "GET"), "admin|/api/v1/files|GET");
  const flat = flattenCatalog();
  assert.equal(flat.length, ROLES.length * frontend.size, "展开组合数应等于 角色数 × 权限点数");
});

test("G14-05 权限矩阵：动态清单、事务批量、diff 预览、错误关联 ID", () => {
  const p = web.permissions;
  assert.match(p, /PERMISSION_CATALOG/, "权限页缺少本地降级事实源");
  assert.match(p, /CATALOG_SOURCE/, "功能点设置未接入服务端清单接口");
  assert.match(p, /ROLE_SOURCE/, "角色下拉未接入角色定义接口");
  assert.match(p, /toMatrixCatalog/, "未把服务端清单转换为矩阵行");
  assert.match(p, /const additions = computed/, "缺少新增授权 diff");
  assert.match(p, /const removals = computed/, "缺少撤销授权 diff");
  assert.match(p, /saveVisible/, "保存前缺少 diff 预览弹窗");
  // 阶段 8 起禁止回归为逐条 POST/DELETE：那会造成部分成功的授权中间态。
  assert.ok(!/api\.post\('\/api\/v1\/authz\/permissions'/.test(p), "禁止回归逐条授予");
  assert.ok(!/api\.delete\('\/api\/v1\/authz\/permissions'/.test(p), "禁止回归逐条撤销");
  assert.match(p, /api\.put\(`\/api\/v1\/roles\//, "保存未走事务化批量接口");
  assert.match(p, /await loadPolicies\(\)/, "提交后未重新拉取服务端真实状态");
  assert.match(p, /loadRequestId/, "加载错误未展示 correlation ID");
  assert.match(p, /canEdit/, "只读账号未做写入口约束");
  // 事务边界提示必须落在业务文案目录，且确实被界面引用。
  const txKey = "本次变更在单个数据库事务内整体替换，要么全部生效，要么全部回滚。";
  assert.ok(TEXT_CATALOG.en[txKey], "业务文案目录缺少事务边界说明");
  assert.match(p, /\$t\('本次变更在单个数据库事务内整体替换/, "界面未展示事务边界说明");
  assert.match(web.request, /err\.requestId\s*=\s*headers\[/, "HTTP 客户端未透传 correlation ID");
});

test("G14-06 用户管理：URL 状态、批量、详细设置、真实活动记录、骨架/空/错误态", () => {
  const u = web.users;
  assert.match(u, /function syncUrl\(\)/, "筛选条件未写入 URL");
  assert.match(u, /router\.replace\(\{ query \}\)/, "URL 同步未使用 replace");
  assert.match(u, /VIEW_STORAGE_KEY/, "缺少本地保存视图");
  assert.match(u, /function bulkAssign\(/, "缺少批量角色操作");
  assert.match(u, /v-permission=/, "新增用户未按权限隐藏");
  assert.match(u, /el-drawer/, "缺少用户详情抽屉");
  assert.match(u, /el-skeleton/, "缺少加载骨架");
  assert.match(u, /requestId|userRequestId/, "错误态缺少 correlation ID");
  assert.match(u, /hasFilters \?/, "未区分首次空态与筛选空态");
  // 阶段 8：活动记录来自真实审计查询，不得再以「接口未提供」占位。
  assert.match(u, /\/api\/v1\/audit-logs/, "活动记录未接入真实审计查询接口");
  assert.match(u, /activities/, "缺少活动记录状态");
  assert.match(u, /\/api\/v1\/users\/\$\{/, "缺少用户详细设置读写接口");
  assert.match(u, /\/password/, "缺少重置密码入口");
  assert.match(u, /status: detailForm\.status/, "用户状态不可修改");
  assert.match(u, /状态由服务端过滤/, "必须如实说明状态服务端过滤、角色当前页过滤");
  // 视图调用的 API 必须落在后端 permitted() 登记的资源对象下。
  const objects = [...new Set([...backendPermissionSet()].map((key) => key.split("|")[0]))];
  for (const view of [web.users, web.permissions]) {
    for (const m of view.matchAll(/['"`](\/api\/v1\/[^'"`\s]+)['"`]/g)) {
      const normalized = m[1].replace(/\$\{[^}]*\}/g, ":id");
      assert.ok(objects.some((obj) => normalized === obj || normalized.startsWith(obj + "/")),
        `视图调用了后端登记之外的接口: ${m[1]}`);
    }
  }
});

test("G14-07 命令面板键盘可达，且语义键全量覆盖（补齐 G7 局部扫描）", () => {
  const p = web.palette;
  assert.match(p, /NAV_ITEMS/, "命令面板未使用导航单一注册表");
  assert.match(p, /isNavVisible\(/, "命令面板未过滤无权菜单");
  assert.match(p, /ctrlKey \|\| event\.metaKey/, "缺少 Ctrl/Cmd+K 快捷键");
  assert.match(p, /keydown\.down\.prevent/, "缺少向下选择");
  assert.match(p, /keydown\.up\.prevent/, "缺少向上选择");
  assert.match(p, /keydown\.enter\.prevent/, "缺少回车打开");
  assert.match(p, /onBeforeUnmount/, "快捷键监听未注销");
  assert.match(p, /focus-visible/, "候选项缺少键盘焦点可见样式");

  const catalog = semanticKeys();
  const base = Object.keys(catalog["zh-CN"]);
  const used = new Set();
  for (const text of sourceText.values()) {
    for (const m of text.matchAll(/\bt\(\s*['"]([A-Za-z][A-Za-z0-9_]*)['"]/g)) used.add(m[1]);
    for (const m of text.matchAll(/(?:labelKey|group|title|key)\s*:\s*['"]([A-Za-z][A-Za-z0-9_]*)['"]/g)) used.add(m[1]);
  }
  assert.ok(used.size >= 45, `语义键引用过少: ${used.size}`);
  for (const key of used) {
    assert.ok(base.includes(key), `前端引用了语义键目录中不存在的 key: ${key}`);
    assert.ok(catalog.en[key], `语义键缺少英文译文: ${key}`);
  }
  for (const lang of Object.keys(catalog)) {
    assert.deepEqual(Object.keys(catalog[lang]).sort(), base.sort(), `${lang} 语义键集不一致`);
  }
  for (const key of Object.keys(TEXT_CATALOG.en)) {
    assert.ok(!base.includes(key), `语义键与业务文案键空间冲突: ${key}`);
  }
});

test("G14-08 阶段 8 边界：契约真实落地、前端隐藏不替代授权、证据边界明确", async () => {
  assert.match(authzGo, /func IsKnownRole\(/, "内置角色判定仍由后端强制");
  assert.match(appGo, /permitted\("/, "服务端强制访问控制未被前端隐藏替代");
  // 阶段 8 用户明确要求角色实体化与审计查询：此处校验它们确实有后端实现，而非前端虚构。
  assert.ok(await exists("deploy/migrations/0016_admin_configurable.sql"), "缺少角色实体与设置字段迁移");
  assert.ok(await exists("internal/rbac/store.go"), "缺少设置数据访问层");
  assert.match(appGo, /\/api\/v1\/audit-logs/, "审计查询路由未真实注册");
  assert.match(appGo, /\/api\/v1\/roles/, "角色定义路由未真实注册");
  // 边界声明必须写进规范，避免把静态门禁当成浏览器验收。
  const spec = await read("docs/standards/前端信息架构与权限管理规范.md");
  assert.match(spec, /不打开浏览器/, "规范缺少证据边界声明");
  assert.match(spec, /前端隐藏只减少无效点击/, "规范必须明确前端隐藏不是授权");
  assert.match(spec, /事务/, "规范必须说明阶段 8 的事务边界");
  assert.match(spec, /阶段 8|Phase 2/, "规范必须列出阶段演进边界");
});

test("G14-09 G14 已接入 CI、Makefile 与规范文档", () => {
  assert.match(workflow, /admin-ia\.test\.mjs/, "CI 未运行 G14");
  assert.match(makefile, /^gates:/m, "Makefile 缺少 gates 目标");
  assert.match(makefile, /tests\/gates\/\*\.test\.mjs/, "Makefile 未以通配方式纳入新门禁");
  assert.match(gatesDoc, /## G14/, "阶段门禁规范未登记 G14");
  // 编号上限从阶段门禁规范动态推导：后续新增 G17+ 不应要求回改历史门禁。
  const highestGate = Math.max(
    ...[...gatesDoc.matchAll(/^## (G\d+)\b/gm)].map((m) => Number(m[1].slice(1)))
  );
  assert.ok(highestGate >= 14, "阶段门禁规范未登记 G14 章节");
  assert.match(docIndex, new RegExp(`G1～G${highestGate}\\b`), "文档索引未更新门禁编号范围");
  assert.match(docIndex, /前端信息架构与权限管理规范/, "文档索引未登记新规范");
});
