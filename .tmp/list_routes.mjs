import { readFile } from "node:fs/promises";

const source = await readFile(new URL("../internal/app/app.go", import.meta.url), "utf8");
const registered = [];
for (const match of source.matchAll(/\{Method: http\.Method(Get|Post|Put|Patch|Delete), Path: "([^"]+)"/g)) {
  const routePath = match[2].replace(/:([A-Za-z0-9_]+)/g, "{$1}");
  registered.push(`${match[1].toLowerCase()} ${routePath}`);
}
registered.sort();
console.log("count", registered.length);
console.log(registered.join("\n"));

const spec = JSON.parse(await readFile(new URL("../docs/api/openapi.json", import.meta.url), "utf8"));
const documented = [];
for (const [route, item] of Object.entries(spec.paths)) {
  for (const method of Object.keys(item)) {
    if (["get", "post", "put", "patch", "delete"].includes(method)) {
      documented.push(`${method} ${route}`);
    }
  }
}
documented.sort();
console.log("\nopenapi count", documented.length);
const missingInOpenapi = registered.filter((x) => !documented.includes(x));
const missingInApp = documented.filter((x) => !registered.includes(x));
console.log("in app not openapi", missingInOpenapi);
console.log("in openapi not app", missingInApp);
