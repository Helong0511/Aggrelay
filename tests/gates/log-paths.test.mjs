// 双平台日志归拢门禁（LP-01～LP-10）：
// Ubuntu 22.04.5 生产：/data/Aggrelay/logs/<类别>/
// Windows 10/11 本机：E:\Aggrelay\logs\<类别>\
// 两侧日志根严格隔离，禁止写入 /var/log、/tmp 或相对 logs/ 目录。
import test from "node:test";
import assert from "node:assert/strict";
import { existsSync } from "node:fs";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");

const UBUNTU_ROOT = "/data/Aggrelay/logs";
const WINDOWS_ROOT = String.raw`E:\Aggrelay\logs`;
const COMMON_CATEGORIES = ["app", "nginx", "redis", "postgres", "pgbouncer", "backup", "audit", "migrate"];
const WINDOWS_EXTRA = ["web"];

const LINUX_CONFIG_FILES = [
  "configs/profiles/l1.yaml",
  "configs/profiles/l2.yaml",
  "configs/profiles/l3.yaml",
  "configs/profiles/l4.yaml",
  "deploy/nginx/nginx.conf.template",
  "deploy/nginx/nginx-cluster.conf.template",
  "deploy/nginx/aggrelay-tls.conf.template",
  "deploy/postgresql/postgresql.conf.template",
  "deploy/redis/aggrelay-redis.conf.template",
  "deploy/pgbouncer/pgbouncer.ini.template",
  "deploy/systemd/aggrelay-go.service",
  "deploy/systemd/aggrelay-go@.service",
  "deploy/systemd/aggrelay-redis.service",
  "scripts/wsl-deploy.ps1",
  "scripts/linux/backup.sh",
];

const WINDOWS_CONFIG_FILES = [
  "scripts/windows/start-local.ps1",
  "scripts/windows/reinstall-web-deps.ps1",
  "scripts/windows/check-env.ps1",
];

// 提取配置/脚本中所有日志绝对路径，用于校验是否越界。
function logPaths(text) {
  const out = [];
  for (const line of text.split(/\r?\n/)) {
    if (/^\s*#/.test(line)) continue;
    if (!/\b(log|logs|Log|LOGS)\b|日志/.test(line)) continue;
    const matches = line.matchAll(/(?:\/data\/Aggrelay\/logs|[A-Za-z]:[\\/]Aggrelay[\\/]logs|\/var\/log\/[A-Za-z0-9_.-]+|\/tmp\/[A-Za-z0-9_.-]+\.log)/g);
    for (const m of matches) out.push(m[0]);
  }
  return out;
}

test("LP-01 Windows 本机分类日志目录与 .gitkeep 齐备", () => {
  for (const c of [...COMMON_CATEGORIES, ...WINDOWS_EXTRA]) {
    const keep = path.join(root, "logs", c, ".gitkeep");
    assert.ok(existsSync(keep), `缺少 logs/${c}/.gitkeep`);
  }
});

test("LP-02 配置与脚本禁止逃逸日志路径（/var/log、/tmp 与相对 logs/）", async () => {
  const files = [...LINUX_CONFIG_FILES, ...WINDOWS_CONFIG_FILES];
  for (const f of files) {
    const text = await read(f);
    assert.doesNotMatch(text, /\/tmp\/[A-Za-z0-9_.-]+\.log/, `${f} 存在 /tmp 日志逃逸`);
    assert.doesNotMatch(text, /\/var\/log\/aggrelay\b/, `${f} 存在 /var/log/aggrelay 日志逃逸`);
    assert.doesNotMatch(text, /LogsDirectory\s*=/, `${f} 不得通过 systemd LogsDirectory 创建 /var/log 日志目录`);
    assert.doesNotMatch(text, /(?:^|\s|[>"'])\.\.?\/logs\//, `${f} 存在相对 logs/ 路径，必须写绝对日志根`);
  }
});

test("LP-03 Ubuntu 生产配置与脚本的日志路径全部落在 /data/Aggrelay/logs", async () => {
  for (const f of LINUX_CONFIG_FILES) {
    const text = await read(f);
    for (const p of logPaths(text)) {
      assert.ok(p.startsWith(UBUNTU_ROOT), `${f} 出现越界日志路径 ${p}`);
    }
  }
});

test("LP-04 Windows 本机 API 配置使用 file 模式并落在 E:\\Aggrelay\\logs\\app", async () => {
  const text = await read("configs/aggrelay-api.local.yaml");
  assert.match(text, /^\s*Mode:\s*file\s*$/m, "本机 API 必须启用 file 日志模式");
  assert.match(text, /^\s*Path:\s*E:[\\/]Aggrelay[\\/]logs[\\/]app\s*$/m, "本机 API 日志路径必须为 E:\\Aggrelay\\logs\\app");
  assert.doesNotMatch(text, /\/data\/Aggrelay\/logs/, "本机配置不得引用 Ubuntu 生产日志根");
  assert.match(text, /^\s*KeepDays:\s*\d+\s*$/m);
  assert.match(text, /^\s*Rotation:\s*(daily|size)\s*$/m);
});

test("LP-05 Windows 本机脚本的日志路径全部落在 E:\\Aggrelay\\logs", async () => {
  const text = await read("scripts/windows/start-local.ps1");
  assert.match(text, /\$Root\s*=\s*'E:\\Aggrelay'/, "启动脚本根目录必须是 E:\\Aggrelay");
  assert.match(text, /\$LogRoot\s*=\s*Join-Path\s+\$Root\s+'logs'/, "日志根必须由 E:\\Aggrelay\\logs 构造");
  assert.doesNotMatch(text, /\/data\/Aggrelay\/logs/, "Windows 本机脚本不得引用 Ubuntu 日志根");
  assert.doesNotMatch(text, /\/tmp\//, "Windows 本机脚本不得使用 /tmp");
  assert.match(text, /api\.stdout-\$stamp\.log/);
  assert.match(text, /vite-\$stamp\.log/);
  assert.match(text, /npm\.cmd run dev \*>/);
  for (const c of [...COMMON_CATEGORIES, ...WINDOWS_EXTRA]) {
    assert.match(text, new RegExp(`'${c}'`), `启动脚本应创建 logs/${c} 分类目录`);
  }
});

test("LP-06 双平台日志根不得串台", async () => {
  for (const f of LINUX_CONFIG_FILES) {
    const text = await read(f);
    assert.doesNotMatch(text, /E:[\\/]Aggrelay[\\/]logs/, `${f} 属于 Ubuntu 侧，不得引用 Windows 日志根`);
  }
  for (const f of WINDOWS_CONFIG_FILES) {
    const text = await read(f);
    assert.doesNotMatch(text, /\/data\/Aggrelay\/logs/, `${f} 属于 Windows 侧，不得引用 Ubuntu 日志根`);
  }
});

test("LP-07 .gitignore 排除 logs 内容但保留分类占位文件", async () => {
  const gi = await read(".gitignore");
  assert.match(gi, /^\/logs\/\*$/m);
  assert.match(gi, /^!\/logs\/\*\/$/m);
  assert.match(gi, /^\/logs\/\*\/\*$/m);
  assert.match(gi, /^!\/logs\/\*\/\.gitkeep$/m);
});

test("LP-08 所有档位配置均启用文件日志与轮转保留", async () => {
  for (const level of ["l1", "l2", "l3", "l4"]) {
    const text = await read(`configs/profiles/${level}.yaml`);
    assert.match(text, /^\s*Mode:\s*file\s*$/m, `${level} 必须为 file 日志`);
    assert.match(text, new RegExp(`^\\s*Path:\\s*${UBUNTU_ROOT}/app\\s*$`, "m"));
    assert.match(text, /^\s*KeepDays:\s*14\s*$/m);
    assert.match(text, /^\s*Compress:\s*true\s*$/m);
    assert.match(text, /^\s*Rotation:\s*daily\s*$/m);
  }
});

test("LP-09 双平台部署文档均声明各自日志根与分类目录", async () => {
  const win = await read("docs/deployment/Windows本机无域名运行指南.md");
  assert.match(win, /E:\\Aggrelay\\logs/);
  assert.match(win, /start-local\.ps1/);
  assert.match(win, /postgresql-%Y-%m-%d\.log/);
  const prod = await read("docs/deployment/生产部署指南.md");
  assert.match(prod, new RegExp(UBUNTU_ROOT.replaceAll("/", "\\/")));
  for (const c of COMMON_CATEGORIES) {
    assert.match(prod, new RegExp(`logs/${c}/`));
  }
});

test("LP-11 错误日志请求快照必须脱敏凭据头", async () => {
  const redact = await read("internal/httpx/redact.go");
  assert.match(redact, /func RedactSensitiveHeaders\(/);
  assert.match(redact, /defer redactHeaders\(r\)/, "panic 路径也必须脱敏");
  for (const h of ["Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key", "X-Auth-Token"]) {
    assert.match(redact, new RegExp(`"${h}"`), `敏感头 ${h} 必须在脱敏清单内`);
  }
  const { appSources } = await import("./_app-sources.mjs");
  const app = await appSources();
  const useRedact = app.indexOf("server.Use(httpx.RedactSensitiveHeaders)");
  const useRequestID = app.indexOf("server.Use(httpx.RequestID)");
  assert.ok(useRedact >= 0, "装配层必须注册请求头脱敏中间件");
  assert.ok(useRedact < useRequestID, "脱敏中间件必须是 server.Use 链的第一项");
});

test("LP-10 Go 源码不得硬编码相对或跨平台的日志目录", async () => {
  const { execFileSync } = await import("node:child_process");
  const files = execFileSync("git", ["-C", root, "ls-files", "cmd", "internal"], { encoding: "utf8" })
    .split(/\r?\n/)
    .filter((f) => f.endsWith(".go") && !f.endsWith("_test.go"));
  for (const f of files) {
    if (!existsSync(path.join(root, f))) continue;
    const text = await read(f);
    assert.doesNotMatch(text, /os\.OpenFile\([^)]*"logs\//, `${f} 不得写相对 logs/ 目录`);
    assert.doesNotMatch(text, /\/var\/log\/|\/tmp\/aggrelay|E:\\Aggrelay\\logs/, `${f} 不得硬编码平台日志路径`);
  }
  assert.ok(WINDOWS_ROOT.endsWith("logs"), "Windows 日志根必须正确");
});
