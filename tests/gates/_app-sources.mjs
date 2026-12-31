// 供门禁读取装配层全部源码，避免把断言绑定到单个 app.go 文件。
// 拆分 app.New 时，门禁覆盖范围自动跟随 internal/app/*.go 扩展。
import { readFile, readdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const appDir = path.join(root, "internal/app");

export async function appSources() {
  const files = (await readdir(appDir))
    .filter((name) => name.endsWith(".go"))
    .sort();
  const parts = await Promise.all(
    files.map((name) => readFile(path.join(appDir, name), "utf8"))
  );
  return parts.join("\n");
}
