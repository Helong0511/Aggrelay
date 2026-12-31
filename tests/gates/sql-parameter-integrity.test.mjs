// G28 Go 层 SQL 参数完整性门禁。
//
// 背景：强制下线曾在 PostgreSQL 16 实机返回 500，根因是 UPDATE 语句使用
//   $1/$2/$4 却只传了 3 个语义参数（多传一个 nil 补位），PG 报 42P18
//   "could not determine data type of parameter $3"；在线状态批量查询曾把
//   unnest() 写进 WHERE，PG 报 0A000 "set-returning functions are not allowed in WHERE"。
// 这两类问题 sqlmock 单测与 go vet 均无法发现，只能在真实 PG 上暴露，故固化为静态门禁。
//
// 校验三条底线：
//   ① 每个含 $n 占位符的 SQL 常量，参数编号必须从 1 连续到最大值，不允许跳号；
//   ② WHERE / ON / HAVING 条件内不得出现集合返回函数；
//   ③ 调用点的实参数量必须与 SQL 常量的最大占位符编号一致（防止补位 nil）。
//
// 边界：静态文本检查，不执行 SQL、不替代真实数据库回放。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");

async function goFiles(dir) {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...await goFiles(full));
    else if (entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) out.push(full);
  }
  return out;
}

// 提取 `const NAME = `...`` 形式的 SQL 常量（含带类型标注的 const 块）。
function sqlConstants(source) {
  const out = new Map();
  const re = /(?:const\s+(\w+)|^\s*(\w+))\s*(?:string\s*)?=\s*`([^`]*)`/gm;
  for (const m of source.matchAll(re)) {
    const name = m[1] || m[2];
    const sql = m[3];
    if (/\$\d+/.test(sql)) out.set(name, sql);
  }
  return out;
}

// 以逗号顶层切分实参，正确跳过嵌套括号与字符串字面量。
function splitArgs(text) {
  const parts = [];
  let depth = 0, start = 0, quote = "";
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (quote) {
      if (ch === "\\") { i++; continue; }
      if (ch === quote) quote = "";
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") { quote = ch; continue; }
    if (ch === "(" || ch === "[" || ch === "{") depth++;
    else if (ch === ")" || ch === "]" || ch === "}") depth--;
    else if (ch === "," && depth === 0) { parts.push(text.slice(start, i).trim()); start = i + 1; }
  }
  const tail = text.slice(start).trim();
  if (tail) parts.push(tail);
  return parts;
}

// 找到 `ExecContext/QueryContext/QueryRowContext(ctx, QUERY, ...)` 的实参串。
function callSites(source, queryName) {
  const generic = /(?:Exec|Query|QueryRow)Context\s*\(/g;
  const out = [];
  for (const m of source.matchAll(generic)) {
    let depth = 1, i = m.index + m[0].length, quote = "";
    for (; i < source.length && depth > 0; i++) {
      const ch = source[i];
      if (quote) {
        if (ch === "\\") { i++; continue; }
        if (ch === quote) quote = "";
        continue;
      }
      if (ch === '"' || ch === "'" || ch === "`") { quote = ch; continue; }
      if (ch === "(" || ch === "[" || ch === "{") depth++;
      else if (ch === ")" || ch === "]") { depth--; if (depth === 0) break; }
      else if (ch === "}") depth--;
    }
    const body = source.slice(m.index + m[0].length, i);
    const args = splitArgs(body);
    // 仅校验直接传入常量名的调用点；`roleSelect + `...`` 这类拼接片段占位符会动态增加，跳过。
    if (args[1] === queryName) out.push(args.length);
  }
  return out;
}

const SRF = /\b(unnest|generate_series|jsonb_array_elements|json_array_elements|regexp_split_to_table)\s*\(/i;

test("G28 Go 层 SQL 占位符编号连续且无集合返回函数误入条件", async () => {
  const files = await goFiles(path.join(root, "internal"));
  assert.ok(files.length > 30, "扫描的 Go 源文件过少，门禁可能失效");
  let checked = 0;
  for (const file of files) {
    const source = await readFile(file, "utf8");
    for (const [name, sql] of sqlConstants(source)) {
      const nums = [...new Set([...sql.matchAll(/\$(\d+)/g)].map((m) => Number(m[1])))]
        .sort((a, b) => a - b);
      const max = nums[nums.length - 1];
      assert.deepEqual(nums, Array.from({ length: max }, (_, i) => i + 1),
        `${path.relative(root, file)} 的 ${name} 占位符跳号: ${nums.join(",")}`);
      for (const m of sql.matchAll(/\b(?:WHERE|ON|HAVING)\b([\s\S]*?)(?=\b(?:ORDER BY|GROUP BY|LIMIT|RETURNING|UNION|FROM|VALUES|SET|JOIN|WHERE|ON|HAVING)\b|$)/gi)) {
        assert.ok(!SRF.test(m[1]),
          `${path.relative(root, file)} 的 ${name} 条件内出现集合返回函数（PG 16/18 报 0A000）`);
      }
      checked++;
    }
  }
  assert.ok(checked >= 60, `校验的 SQL 常量过少: ${checked}`);
});

test("G28 SQL 常量调用点实参数量与占位符数量一致", async () => {
  const files = await goFiles(path.join(root, "internal"));
  let checkedCalls = 0;
  for (const file of files) {
    const source = await readFile(file, "utf8");
    const constants = sqlConstants(source);
    if (constants.size === 0) continue;
    for (const [name, sql] of constants) {
      const max = Math.max(...[...sql.matchAll(/\$(\d+)/g)].map((m) => Number(m[1])));
      // 实参前两位固定为 ctx 与 SQL 常量名，其后才是占位符实参。
      for (const argc of callSites(source, name)) {
        assert.equal(argc - 2, max,
          `${path.relative(root, file)} 调用 ${name} 传了 ${argc - 2} 个参数，但 SQL 使用 $${max}（禁止补位 nil 或漏参）`);
        checkedCalls++;
      }
    }
  }
  assert.ok(checkedCalls >= 20, `校验的调用点过少: ${checkedCalls}`);
});
