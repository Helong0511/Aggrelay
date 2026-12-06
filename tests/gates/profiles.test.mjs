import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const budget = JSON.parse(await readFile(path.join(root, "configs/resource-budget.json"), "utf8"));
const names = ["l1", "l2", "l3", "l4"];
const featureKeys = [
  "registration", "files", "chunkedUpload", "tasks", "events", "webhooks", "notifications",
];

test("G5 四个档位均已定义且与顶层 L2 基线一致", () => {
  assert.ok(budget.profiles, "必须存在 profiles 矩阵");
  assert.deepEqual(Object.keys(budget.profiles), names);
  const l2 = budget.profiles.l2;
  assert.equal(l2.target.memoryMiB, budget.target.memoryMiB);
  assert.equal(l2.target.cpuCores, budget.target.cpuCores);
  assert.equal(l2.target.diskGB, budget.target.diskGB);
  assert.equal(l2.serviceMemoryMaxMiB, 6400);
  assert.equal(l2.hostReserveMiB, budget.hostReserveMiB);
});

test("G5 每档内存预算闭合且不超过目标内存", () => {
  for (const name of names) {
    const p = budget.profiles[name];
    const sum = Object.values(p.services).reduce((total, s) => total + s.memoryMaxMiB, 0);
    assert.equal(sum, p.serviceMemoryMaxMiB, `${name} 服务上限合计与声明不一致`);
    assert.ok(
      p.serviceMemoryMaxMiB + p.hostReserveMiB <= p.target.memoryMiB,
      `${name} 必须保留主机安全余量`,
    );
    assert.ok(p.hostReserveMiB > 0, `${name} 主机余量必须为正`);
    for (const [service, conf] of Object.entries(p.services)) {
      assert.ok(conf.memoryMaxMiB > 0, `${name}.${service} 内存上限必须为正`);
    }
  }
});

test("G5 Go 运行时参数与档位硬件匹配", () => {
  for (const name of names) {
    const p = budget.profiles[name];
    assert.equal(p.go.goMaxProcs, p.target.cpuCores, `${name} GOMAXPROCS 应等于目标核数`);
    assert.ok(p.go.goMemLimitMiB < p.services.go.memoryMaxMiB, `${name} GOMEMLIMIT 应低于 cgroup 上限`);
    assert.ok(p.go.apiMaxOpenConns > 0, `${name} 连接池上限必须为正`);
  }
});

test("G5 档位资源规模单调不降", () => {
  for (let i = 1; i < names.length; i += 1) {
    const prev = budget.profiles[names[i - 1]];
    const cur = budget.profiles[names[i]];
    assert.ok(cur.target.cpuCores >= prev.target.cpuCores, `${names[i]} 核数不应低于 ${names[i - 1]}`);
    assert.ok(cur.target.memoryMiB >= prev.target.memoryMiB, `${names[i]} 内存不应低于 ${names[i - 1]}`);
    assert.ok(
      cur.go.apiMaxOpenConns >= prev.go.apiMaxOpenConns,
      `${names[i]} 连接池上限不应低于 ${names[i - 1]}`,
    );
  }
});

test("G5 功能集完整且 L1 已裁剪重后台模块", () => {
  for (const name of names) {
    const features = budget.profiles[name].features;
    assert.deepEqual(Object.keys(features).sort(), [...featureKeys].sort(), `${name} 功能键集合不完整`);
    for (const key of featureKeys) {
      assert.equal(typeof features[key], "boolean", `${name}.${key} 必须是布尔值`);
    }
  }
  const l1 = budget.profiles.l1.features;
  assert.ok(l1.files && l1.registration, "L1 应保留文件中心与注册审批");
  for (const key of ["chunkedUpload", "tasks", "events", "webhooks", "notifications"]) {
    assert.equal(l1[key], false, `L1 应关闭 ${key}`);
  }
  for (const name of ["l2", "l3", "l4"]) {
    for (const key of featureKeys) {
      assert.equal(budget.profiles[name].features[key], true, `${name} 默认应启用 ${key}`);
    }
  }
});

test("G5 组件拓扑与外置依赖声明一致", () => {
  for (const name of names) {
    const p = budget.profiles[name];
    assert.ok(Array.isArray(p.topology) && p.topology.length > 0, `${name} 必须声明拓扑`);
    assert.ok(p.topology.includes("go-api") || p.topology.includes("go-api-pool"), `${name} 缺少应用节点`);
  }
  assert.equal(budget.profiles.l1.redis.enabled, false, "L1 不启用 Redis");
  assert.equal(budget.profiles.l1.pgbouncer.enabled, false, "L1 不启用 PgBouncer");
  for (const name of ["l3", "l4"]) {
    assert.equal(budget.profiles[name].redis.external, true, `${name} Redis 应外置`);
  }
  assert.equal(budget.profiles.l4.redis.mode, "cluster", "L4 应使用 Redis 集群模式");
  assert.equal(budget.profiles.l4.storage.mode, "object", "L4 应使用共享对象存储");
});
