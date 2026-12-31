// 双平台兼容性门禁：Windows 10/11（开发测试）与 Ubuntu 22.04.5（生产上线）。
// 目的：把「本机跑通、上线炸掉」的跨平台差异固化为静态约束。
import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

const git = (...args) =>
  execFileSync("git", ["-C", root, ...args], { encoding: "utf8", maxBuffer: 32 * 1024 * 1024 });

const tracked = git("ls-files", "-z")
  .split("\0")
  .filter(Boolean);

async function collect(dir, ext) {
  const out = [];
  const walk = async (rel) => {
    for (const entry of await readdir(path.join(root, rel), { withFileTypes: true })) {
      const next = `${rel}/${entry.name}`;
      if (entry.isDirectory()) {
        if (entry.name !== "node_modules" && entry.name !== "dist") await walk(next);
      } else if (entry.name.endsWith(ext)) {
        out.push(next);
      }
    }
  };
  await walk(dir);
  return out.sort();
}

test("XP-01 版本控制属性锁定换行与迁移文件字节", async () => {
  const attrs = await read(".gitattributes");
  assert.match(attrs, /\*\.sh text eol=lf/, ".sh 必须强制 LF，避免 CRLF 进入 Linux bash");
  assert.match(attrs, /\*\.sql -text/, "SQL 文件禁止换行归一化（G17-02 与 schema_migrations.checksum 锁死字节）");
  assert.match(attrs, /\*\.go text eol=lf/, "Go 源码统一 LF");
});

test("XP-02 Linux 部署脚本在 Git 索引中具备可执行位且为 LF", async () => {
  const index = new Map(
    git("ls-files", "-s", "-z")
      .split("\0")
      .filter(Boolean)
      .map((line) => {
        const [meta, file] = line.split("\t");
        return [file, meta.split(/\s+/)[0]];
      })
  );
  const scripts = tracked.filter((f) => f.startsWith("scripts/linux/") && f.endsWith(".sh"));
  assert.ok(scripts.length >= 5, "缺少 Linux 部署脚本");
  for (const f of scripts) {
    assert.equal(index.get(f), "100755", `${f} 缺少可执行位：Ubuntu 直接执行会 Permission denied`);
    const raw = readFileSync(path.join(root, f));
    assert.ok(raw.subarray(0, 2).equals(Buffer.from("#!")), `${f} 缺少 shebang`);
    assert.ok(!raw.includes(Buffer.from("\r\n")), `${f} 含 CRLF，Linux bash 会解析失败`);
  }
});

test("XP-03 SQL 文件换行未被版本控制转换", () => {
  // 只检测换行转换，不与「内容编辑是否暂存」耦合：git ls-files --eol 的 i/ 与 w/
  // 分别给出索引与工作区的实际换行；core.autocrlf 误开时会显示 w/crlf。
  // 字节级漂移由 G17-02（台账 SHA-256 与迁移文件实时比对）与 XP-01（-text 属性）兜底。
  const entries = git("ls-files", "--eol", "-z").split("\0").filter(Boolean);
  const sqlFiles = entries.filter((line) => line.slice(line.indexOf("\t") + 1).endsWith(".sql"));
  assert.ok(sqlFiles.length >= 45, "SQL 文件数量异常");
  for (const line of sqlFiles) {
    const f = line.slice(line.indexOf("\t") + 1);
    assert.match(line, /\bi\/lf\b/, `${f} 索引换行不是 LF`);
    assert.match(line, /\bw\/lf\b/, `${f} 工作区换行被转换：会破坏 SHA-256 迁移校验`);
    const disk = readFileSync(path.join(root, f));
    assert.ok(!disk.includes(Buffer.from("\r\n")), `${f} 工作区含 CRLF`);
  }
});

test("XP-04 Go 生产代码不依赖 Windows 专属路径且嵌入 IANA 时区库", async () => {
  const files = [...(await collect("cmd", ".go")), ...(await collect("internal", ".go"))]
    .filter((f) => !f.endsWith("_test.go"));
  assert.ok(files.length > 100, "Go 源码覆盖面异常");
  for (const f of files) {
    const text = await read(f);
    assert.ok(!/(?<![A-Za-z0-9])[A-Za-z]:[\\/]/.test(text), `${f} 含硬编码 Windows 绝对路径`);
  }
  const i18n = await read("internal/i18n/i18n.go");
  assert.match(i18n, /_ "time\/tzdata"/,
    "必须嵌入 tzdata：Windows 用 Go 自带 zoneinfo.zip，Ubuntu 依赖系统 tzdata，静态二进制可能缺失");
});

test("XP-05 平台构建标签文件成对存在，交叉编译覆盖完整", () => {
  const goFiles = tracked.filter((f) => f.startsWith("internal/") && f.endsWith(".go"));
  const tagged = goFiles.filter((f) => /collector_(linux|windows|other)\.go|cpu_(linux|other)\.go/.test(f));
  assert.equal(tagged.length, 5, "平台专属文件集合变化，需复核构建标签");
  for (const f of ["internal/resload/collector_linux.go", "internal/resload/collector_windows.go",
    "internal/resload/collector_other.go", "internal/resload/cpu_linux.go", "internal/resload/cpu_other.go"]) {
    assert.ok(tracked.includes(f), `缺少 ${f}`);
  }
});

test("XP-06 live 联调脚本不固化真实资产或 Windows 本机路径", async () => {
  const scripts = tracked.filter((f) => f.startsWith("tests/") && f.endsWith(".live.py"));
  assert.ok(scripts.length >= 1, "缺少 live 联调脚本");
  const docDomain = "yh-" + "ad.com";
  const realIP = ["43", "159", "228", "15"].join(".");
  for (const f of scripts) {
    const text = await read(f);
    assert.ok(!text.includes(docDomain), `${f} 固化真实生产域名`);
    assert.ok(!text.includes(realIP), `${f} 固化真实公网 IP`);
    assert.ok(!/[A-Za-z]:\\Users\\/.test(text), `${f} 固化 Windows 本机用户目录`);
  }
});

test("XP-07 构建与部署入口在两平台一致可用", async () => {
  const makefile = await read("Makefile");
  assert.match(makefile, /node --test "tests\/gates\/\*\.test\.mjs"/,
    "Makefile 的 glob 必须加引号交给 Node 展开，否则 PowerShell/cmd 不展开");
  const guide = await read("docs/deployment/生产部署指南.md");
  assert.match(guide, /Ubuntu 22\.04\.5/, "部署指南须明确生产目标系统");
  assert.match(guide, /13\.1 安装 Node\.js/, "部署指南须包含 Node.js 安装步骤（Ubuntu 默认源版本过低）");
});

test("XP-08 建库脚本支持 Windows 无 C.UTF-8 的 locale 覆盖", async () => {
  const sql01 = await read("sql/01_创建数据库.sql");
  assert.match(sql01, /db_locale/, "01_创建数据库.sql 未提供 db_locale 变量");
  assert.match(sql01, /LC_COLLATE :'db_locale'/, "LC_COLLATE 未使用可注入变量");
  assert.match(sql01, /LC_CTYPE :'db_locale'/, "LC_CTYPE 未使用可注入变量");
  assert.match(sql01, /db_locale=C/, "未给出 Windows 的 -v db_locale=C 用法");
  const readme = await read("sql/README.md");
  assert.match(readme, /db_locale=C/, "建库说明未登记 Windows locale 覆盖方法");
});

test("XP-09 目标数据库版本锁定 PostgreSQL 18.7，杜绝文档/模板漂移", async () => {
  // 2026-12-23 决策：18.7 是 18 分支最新稳定 minor（含两个高危 CVE 修复），
  // 19.0 为新大版本 .0 暂不用于生产。版本策略是唯一事实源，其余文件必须与之一致。
  const policy = await read("docs/architecture/版本策略.md");
  assert.match(policy, /\| PostgreSQL \| 18\.7/, "版本策略未锁定 PostgreSQL 18.7");
  assert.match(policy, /2026-12-23 PostgreSQL 目标版本 16\.16 → 18\.7/, "缺少版本升级决策记录");
  assert.match(policy, /CVE-2026-116306/, "决策记录未登记 18.7 修复的安全项");
  assert.match(policy, /本机实测（Windows 10\/11，无域名）/, "决策记录缺少本机实测边界");
  assert.match(await read("sql/README.md"), /适用版本：PostgreSQL 18\.7/, "基线说明版本未同步");
  assert.match(await read("sql/01_创建数据库.sql"), /目标 PostgreSQL 18\.7/, "建库脚本版本注释未同步");
  assert.match(await read("sql/install.sql"), /目标 PostgreSQL 18\.7/, "install.sql 版本注释未同步");

  const guide = await read("docs/deployment/生产部署指南.md");
  assert.match(guide, /postgresql-18 postgresql-client-18/, "生产安装仍是 16 的包名");
  assert.match(guide, /postgresql@18-main/, "systemd 单元仍是 16-main");
  assert.match(guide, /\/etc\/postgresql\/18\/main\//, "配置目录仍是 16");
  assert.match(await read("deploy/postgresql/postgresql.conf.template"),
    /\/etc\/postgresql\/18\/main\/conf\.d\//, "PG 配置模板安装路径仍是 16");
  assert.match(await read("scripts/wsl-deploy.ps1"),
    /postgresql-18 postgresql-client-18/, "WSL 部署脚本仍是 16 的包名");
  assert.match(await read("tests/gates/config-templates.test.mjs"),
    /postgresql@18-main\.service\.d/, "systemd drop-in 门禁路径仍是 16-main");

  const dropins = tracked.filter((f) => f.startsWith("deploy/systemd/postgresql@"));
  assert.ok(dropins.includes("deploy/systemd/postgresql@18-main.service.d/30-aggrelay-resources.conf"),
    "缺少 18-main 的 systemd 资源覆盖");
  assert.ok(!dropins.some((f) => f.includes("16-main")), "仍残留 16-main 的 systemd 资源覆盖");

  // 历史验证报告与迁移文件头部注释保留原证据，不得被批量改写（见版本策略 §5.4）。
  assert.match(await read("deploy/migrations/0010_tasks.sql"), /目标 PostgreSQL 16/,
    "迁移文件字节被 G17-02 SHA-256 台账锁定，不应改写历史注释");
});

test("XP-10 前端 lock 统一官方源，保证 Windows 本机 / Ubuntu 生产 / CI 三方互不影响", async () => {
  // web/package-lock.json 是本机测试、Ubuntu 生产与 GitHub Actions 共用的文件，禁止绑定任一
  // 云厂商镜像：2026-12-23 本机实测曾因 129 条 http://mirrors.tencentyun.com/npm/（腾讯云 VPC
  // 内网域名）报 getaddrinfo ENOTFOUND，npm ci 失败、.bin 缺失，进而 'vite' 不是内部或外部命令。
  // 中间态改为公网 mirrors.cloud.tencent.com/npm/ 虽修好本机，仍把共享文件绑到特定云；最终统一
  // 为官方 https://registry.npmjs.org/（241 条 resolved 全一致，integrity 不变），三方都不依赖镜像。
  const lock = JSON.parse(await read("web/package-lock.json"));
  const hosts = new Set();
  for (const pkg of Object.values(lock.packages || {})) {
    if (pkg.resolved) hosts.add(new URL(pkg.resolved).host);
  }
  assert.ok(hosts.size > 0, "lock 中没有 resolved 下载地址");
  assert.deepEqual([...hosts].sort(), ["registry.npmjs.org"],
    "lock 的 resolved 必须统一为官方源，不得混入内网或厂商镜像（Windows/Ubuntu/CI 三方共用）");
  assert.ok(!/mirrors\.tencentyun\.com|mirrors\.cloud\.tencent\.com/.test(JSON.stringify(lock)),
    "lock 中仍残留云厂商镜像地址");
  // CI 与生产侧都必须按 lock 做可复现安装，不能退回 npm install（会重写 lock 带回镜像绑定）。
  assert.match(await read(".github/workflows/quality.yml"), /npm ci --no-audit --no-fund/,
    "CI 未使用可复现安装");
  assert.match(await read("docs/deployment/生产部署指南.md"), /npm ci --no-audit --no-fund/,
    "生产部署指南未使用可复现安装");
});

test("XP-11 本机专属配置与端口不得流入 Ubuntu 生产侧", async () => {
  // 硬约束：Windows 10/11 只做本机测试，Ubuntu 22.04.5 是正式生产，两边互不影响。
  // 本机专属：configs/aggrelay-api.local.yaml（gitignore 排除）、PG 端口 5433、l1/Cache=none/console、
  // localhost:5173；生产专属：l2 + PgBouncer 6432 + Redis + /data/Aggrelay/logs/app + systemd + Nginx。
  assert.match(await read(".gitignore"), /\/configs\/\*\.local\.yaml/,
    "本机本地配置未被忽略，可能误入库影响生产");
  assert.ok(!tracked.includes("configs/aggrelay-api.local.yaml"),
    "本机专属配置已被 git 跟踪，会污染生产检出");
  for (const f of ["configs/profiles/l2.yaml", "deploy/postgresql/postgresql.conf.template"]) {
    const text = await read(f);
    assert.ok(!/:5433\b/.test(text), `${f} 混入本机 PG 端口 5433`);
    assert.ok(!/localhost:5173/.test(text), `${f} 混入本机 Vite 入口`);
    assert.ok(!/Cache:\s*none/.test(text), `${f} 混入本机 Cache=none`);
  }
  assert.match(await read("docs/deployment/Windows本机无域名运行指南.md"),
    /适用环境：Windows 10\/11 开发测试机；生产环境仍为 Ubuntu 22\.04\.5 LTS/,
    "本机指南未声明环境边界");
  assert.match(await read("docs/deployment/生产部署指南.md"), /Ubuntu 22\.04\.5/,
    "生产部署指南未锁定 Ubuntu 22.04.5");
});

test("XP-12 双平台软件版本矩阵契合，go.mod / CI / 生产指南 / 版本策略一致", async () => {
  // 版本契合的事实源：版本策略 §1 与 §6。Windows 本机侧允许 Node 22.23.4 的已记录偏差，
  // CI 与 Ubuntu 22.04.5 生产构建机必须同为 24.14.0；共享文件不得偏向任一侧。
  const policy = await read("docs/architecture/版本策略.md");
  const prod = await read("docs/deployment/生产部署指南.md");
  const ci = await read(".github/workflows/quality.yml");
  const mod = await read("go.mod");
  const budget = JSON.parse(await read("configs/resource-budget.json"));

  assert.match(mod, /^go 1\.27\.4$/m, "go.mod 的 go 指令不是 1.27.4");
  assert.match(policy, /\| Go \| 首选 1\.27\.4/, "版本策略 Go 目标与 go.mod 不一致");
  assert.match(policy, /\| Ubuntu \| \*\*22\.04\.5 LTS\*\*/, "版本策略生产 OS 不是 22.04.5");
  assert.equal(budget.target.operatingSystem, "Ubuntu 22.04.5 LTS",
    "资源预算 OS 与生产目标不一致");
  assert.match(ci, /node-version: 24\.14\.0/, "CI Node 版本不是 24.14.0");
  assert.match(prod, /24\.14\.0 \/ 11\.x/, "生产构建机 Node 版本与 CI 不一致");
  assert.match(prod, /\| PostgreSQL \| \*\*18\.7\*\*/, "生产版本栈 PostgreSQL 未同步 18.7");
  assert.match(prod, /\| PgBouncer \| \*\*1\.26\.1\*\*/, "生产版本栈 PgBouncer 未锁定 1.26.1");
  assert.match(prod, /\| Redis \| \*\*7\.4\.12\*\*/, "生产版本栈 Redis 未锁定 7.4.12");
  assert.match(prod, /postgresql-18 postgresql-client-18/, "生产安装包名仍是 16");

  // 依赖状态复核：go-zero / JWT / Casbin 已引入并锁定，GORM 未引入（实际用 pgx/v5）。
  assert.doesNotMatch(policy, /\| go-zero \|[^\n]*尚未引入/, "版本策略仍称 go-zero 未引入");
  assert.doesNotMatch(policy, /\| JWT \|[^\n]*尚未引入/, "版本策略仍称 JWT 未引入");
  assert.doesNotMatch(policy, /\| Casbin \|[^\n]*尚未引入/, "版本策略仍称 Casbin 未引入");
  for (const dep of [
    /github\.com\/zeromicro\/go-zero v1\.10\.3/,
    /github\.com\/golang-jwt\/jwt\/v5 v5\.3\.0/,
    /github\.com\/casbin\/casbin\/v3 v3\.11\.0/,
    /github\.com\/jackc\/pgx\/v5 v5\.13\.0/,
  ]) assert.match(mod, dep, `go.mod 缺少策略声明的依赖版本: ${dep}`);
});

test("XP-13 本机依赖重装必须先停 Vite，且修复手段不得流入生产侧", async () => {
  // 2026-12-23 实测：Vite 运行时 esbuild.exe 被进程持有，npm ci 删除整个 node_modules 报
  // EPERM / syscall unlink / errno -4048；与管理权限、杀毒软件无关，必须先停前端窗口。
  // 修复必须限定在 Windows 本机侧，共享文件与 Ubuntu 生产/CI 安装路径不变。
  const guide = await read("docs/deployment/Windows本机无域名运行指南.md");
  const script = await read("scripts/windows/reinstall-web-deps.ps1");
  assert.match(guide, /EPERM/, "本机指南未记录 EPERM 根因");
  assert.match(guide, /reinstall-web-deps\.ps1/, "本机指南未给出一键重建脚本");
  assert.match(guide, /ExecutionPolicy Bypass/, "本机指南未给出不改系统策略的调用方式");
  assert.match(script, /Stop-Process/, "重建脚本未清理占用进程");
  assert.match(script, /npm\.cmd ci --no-audit --no-fund/, "重建脚本未使用可复现安装");
  assert.match(script, /Get-NetTCPConnection -LocalPort 5173/, "重建脚本未按端口定位 Vite");
  assert.match(script, /\[regex\]::Escape\(\$webDir\)/, "重建脚本未按项目路径限定进程范围");
  for (const f of [".github/workflows/quality.yml", "docs/deployment/生产部署指南.md"]) {
    assert.doesNotMatch(await read(f), /reinstall-web-deps/, `${f} 引用了 Windows 本机专用脚本`);
  }
});

test("XP-14 默认凭据零容忍：禁止真实形状令牌与默认机器人常量入库", async () => {
  // 2026-12-29 全维度审核 BLK-01：生产源码曾写入真实格式的 Telegram Bot Token，
  // 由首次启动自动注入默认令牌的引导函数加密落库并被母版派生平台继承。
  // 供应链门禁不能只枚举已发现的坏值，必须同时禁止「凭据形状」与「默认凭据注入模式」。
  // 注意：本门禁与 tests/telegram.test.mjs 需要书写禁令描述，故标识符以片段拼接，避免自命中。
  const sourceRoots = ["cmd", "internal", "web/src", "configs", "deploy", "scripts", "sql", "tests"];
  const textExt = /\.(go|js|mjs|ts|vue|yaml|yml|json|sql|sh|ps1|conf|tpl|env|ini|py)$/i;
  const files = tracked.filter((f) =>
    sourceRoots.some((dir) => f.startsWith(dir + "/")) &&
    textExt.test(f) &&
    f !== "web/package-lock.json" &&
    existsSync(path.join(root, f))
  );
  assert.ok(files.length > 300, "凭据扫描覆盖面异常");
  const tokenShape = /\b\d{8,10}:[A-Za-z0-9_-]{35}\b/;
  const forbiddenIdentifier = new RegExp(
    "\\b" + ["default", "Bot", "Token"].join("") + "\\b|\\b" + ["ensure", "Default", "Token"].join("") + "\\b"
  );
  for (const f of files) {
    const text = await read(f);
    assert.doesNotMatch(text, tokenShape, `${f} 含真实形状的 Telegram Bot Token，必须立即轮换并移除`);
    assert.doesNotMatch(text, forbiddenIdentifier,
      `${f} 含默认机器人令牌注入标识符，违反 S-14 默认凭据零容忍原则`);
  }
  const service = await read("internal/modules/telegram/service.go");
  assert.match(service, /默认凭据零容忍/);
  assert.match(await read("docs/standards/部署安全与代码保护规范.md"), /S-14/);
});
