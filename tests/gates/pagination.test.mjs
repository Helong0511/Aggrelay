// G13 分页一致性与架构层门禁。
// 覆盖：OFFSET 漂移、深分页、COUNT 口径、游标单字段/时间精度/严格不等式/条件绑定、
// 前端竞态与页码缓存、写主读从、ES 深度分页、异构索引与分库分表归并。
// 静态断言；运行时游标行为由 internal/pagination 与 internal/api 的 Go 单测覆盖。
// 边界：不打开浏览器、不连接真实 ES / 分库分表 / 主从集群。
import test from "node:test";
import { appSources } from "./_app-sources.mjs";
import assert from "node:assert/strict";
import { readFile, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

const STORES = [
  "internal/user/store.go",
  "internal/filemeta/filemeta.go",
  "internal/event/store.go",
  "internal/task/store.go",
  "internal/notify/store.go",
  "internal/registration/store.go"
];
const LIST_APIS = [
  "internal/api/files.go",
  "internal/api/events.go",
  "internal/api/notifications.go",
  "internal/api/registration.go",
  "internal/api/tasks.go",
  "internal/api/users.go"
];

const keyset = await read("internal/pagination/keyset.go");
const keysetTest = await read("internal/pagination/keyset_test.go");
const useList = await read("web/src/composables/useList.js");
const appGo = await appSources();
const spec = await read("docs/standards/并发缓存与分页一致性规范.md");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");

test("G13-01 后端业务 SQL 禁止 OFFSET 相对位置分页", async () => {
  const forbidden = /\bOFFSET\s+(?:\$\d+|\d+)/i;
  const violations = [];
  for (const relative of STORES) {
    const text = await read(relative);
    for (const [i, line] of text.split("\n").entries()) {
      const stripped = line.trimStart();
      if (stripped.startsWith("//") || stripped.startsWith("*")) continue;
      if (forbidden.test(line)) violations.push(`${relative}:${i + 1}`);
    }
  }
  assert.deepEqual(violations, [], `列表 SQL 不得使用 OFFSET:\n${violations.join("\n")}`);
});

test("G13-02 每个列表存储使用严格不等式 + 唯一双字段排序键", async () => {
  for (const relative of STORES) {
    const text = await read(relative);
    assert.match(text, /\([\w_]+,\s*id\)\s*</, `${relative} 缺少双字段严格小于谓词`);
    assert.match(text, /ORDER BY [\w_]+ (?:ASC|DESC), id (?:ASC|DESC)/, `${relative} 排序键不唯一`);
    assert.ok(!/\([\w_]+,\s*id\)\s*<=/.test(text), `${relative} 禁止 <=（边界行会重复）`);
    assert.match(text, /LIMIT/i, `${relative} 必须有单页上限`);
  }
});

test("G13-03 游标契约：微秒精度、查询指纹绑定、v1 兼容、严格谓词", () => {
  assert.match(keyset, /Truncate\(time\.Microsecond\)/, "必须归一到 PG timestamptz 微秒精度");
  assert.match(keyset, /func Fingerprint\(/, "游标必须绑定查询条件");
  assert.match(keyset, /ErrCursorQueryMismatch/);
  assert.match(keyset, /StrictDescPredicate/);
  assert.match(keyset, /parts\[1\] != expectedFingerprint/);
  assert.match(keyset, /len\(parts\) == 2/, "必须兼容 v1 历史游标，避免破坏存量客户端");
  assert.match(keyset, /不绑定 limit/, "limit 不得进入指纹");
  assert.match(keysetTest, /TestNormalizeTimeTruncatesToPostgreSQLPrecision/);
  assert.match(keysetTest, /TestDecodeRejectsTamperedCursors/);
  assert.match(keysetTest, /TestDecodeLegacyCursorRemainsCompatibleButUnbound/);
});

test("G13-04 六个列表 API 全部接入游标条件绑定校验", async () => {
  for (const relative of LIST_APIS) {
    const text = await read(relative);
    assert.match(text, /listCursorFingerprint\(/, `${relative} 未生成绑定指纹`);
    assert.match(text, /assertListCursorBinding\(/, `${relative} 未校验游标与查询条件`);
    assert.match(text, /encodeListCursor\([^\n]*fp\)/, `${relative} 响应游标未绑定指纹`);
  }
  assert.match(appGo, /listDB = sqlDB/, "连续翻页必须走主库");
});

test("G13-05 前端分页标准件：游标优先、竞态防护、禁止页码缓存", () => {
  assert.match(useList, /mode = 'cursor'/, "默认必须是键集游标模式");
  assert.match(useList, /next_cursor/, "必须消费服务端不透明游标");
  assert.match(useList, /requestSeq/, "必须有递增请求序号，丢弃过期响应");
  assert.match(useList, /AbortController/, "必须能取消过期请求");
  assert.match(useList, /seq !== requestSeq\.value\) return/, "过期响应必须被丢弃");
  assert.match(useList, /resetCursorChain\(/, "筛选/页大小变化必须重置游标链");
  assert.match(useList, /loadAll\(\)/, "批量同步必须走游标链而非页码循环");
  assert.match(useList, /maxPages/, "批量同步必须有页数上限");
  assert.match(useList, /totalCount/, "兼容 offset 模式仍需保留计数变量");
  assert.ok(!/localStorage|sessionStorage/.test(useList), "禁止缓存「第 N 页」结果");
  assert.ok(!/page\.value\s*\+\s*1;[\s\S]{0,120}api\.get/.test(useList), "禁止用页码递增循环做批量同步");
});

test("G13-06 规范逐项覆盖前端 / 后端 / 架构层分页陷阱", () => {
  const terms = [
    "OFFSET", "相对位置漂移", "深分页", "页大小", "页码", "COUNT", "批量同步",
    "排序字段不唯一", "游标只记单字段", "时间精度", "排序字段可更新", ">=",
    "NULL", "混合排序方向", "函数排序", "锚点", "游标脱离原查询条件",
    "第 N 页", "ZSET", "LRANGE", "页码 key", "TTL", "大 key",
    "写主读从", "主从延迟", "Sentinel", "脑裂", "分库分表", "ES", "from+size",
    "search_after", "PIT", "tie-breaker", "异构索引"
  ];
  for (const term of terms) {
    assert.ok(spec.includes(term), `规范缺少「${term}」的处置说明`);
  }
});

test("G13-07 G13 已接入 CI 与阶段门禁规范", async () => {
  assert.match(workflow, /pagination\.test\.mjs/, "CI 未运行 G13");
  assert.match(gatesDoc, /## G13/, "阶段门禁规范未登记 G13");
  assert.ok(await exists("docs/reports/verification/20261206-并发缓存分页架构专项评估.md"));
});

test("G13-08 前端目录以嵌套 module 隔离 Go 工具链，避免 node_modules 干扰 ./...", async () => {
  // 目录改名后 web/node_modules 位于仓库根下；Go 的 ./... 会遍历它，
  // npm 安装期间的临时断链会让 go build ./... 失败。嵌套 go.mod 让 Go 跳过该子树。
  assert.ok(await exists("web/go.mod"), "缺少前端目录的 Go 工具链隔离文件");
  const mod = await read("web/go.mod");
  assert.match(mod, /module aggrelay\/web-frontend/);
  assert.match(mod, /node_modules/, "必须记录隔离目的，避免被误删");
});
