import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const budget = JSON.parse(await readFile(path.join(root, "configs/resource-budget.json"), "utf8"));

function sum(values) {
  return values.reduce((total, value) => total + value, 0);
}

test("G2 内存上限同达时仍保留主机安全余量", () => {
  const services = Object.values(budget.services);
  const high = sum(services.map((service) => service.memoryHighMiB));
  const max = sum(services.map((service) => service.memoryMaxMiB));
  assert.equal(budget.target.memoryMiB, 8192);
  assert.equal(high, 4992);
  assert.equal(max, 6400);
  assert.equal(max + budget.hostReserveMiB, budget.target.memoryMiB);
  assert.ok(budget.hostReserveMiB >= 1536);
  for (const [name, service] of Object.entries(budget.services)) {
    assert.ok(service.memoryHighMiB < service.memoryMaxMiB, `${name} MemoryHigh 必须低于 MemoryMax`);
    assert.ok(service.tasksMax > 0 && service.limitNoFile > 0, `${name} 任务与句柄必须有界`);
  }
  assert.ok(budget.go.goMemLimitMiB < budget.services.go.memoryMaxMiB);
  assert.ok(budget.redis.maxMemoryMiB < budget.services.redis.memoryMaxMiB);
});

test("G2 PostgreSQL 内存放大场景处于规划上限内", () => {
  const pg = budget.postgresql;
  const estimated = pg.sharedBuffersMiB
    + pg.maxConnections * pg.workMemMiB * pg.memoryNodesPerQueryForBudget
    + pg.maintenanceWorkersForBudget * pg.maintenanceWorkMemMiB
    + pg.baseAndConnectionOverheadMiB;
  assert.equal(estimated, 2224);
  assert.ok(estimated < budget.services.postgresql.memoryMaxMiB);
  assert.ok(pg.effectiveCacheSizeMiB > pg.sharedBuffersMiB, "effective_cache_size 是规划器估算，不计入分配");
});

test("G2 Go/PgBouncer/PostgreSQL 连接预算闭合", () => {
  const goTotal = budget.go.apiMaxOpenConns + budget.go.workerMaxOpenConns;
  const bounce = budget.pgbouncer;
  const pg = budget.postgresql;
  assert.equal(goTotal, 40);
  assert.equal(goTotal, budget.concurrency.databaseMaxConcurrent);
  assert.ok(goTotal <= bounce.maxDbConnections);
  assert.ok(bounce.maxDbConnections + pg.reservedConnections <= pg.maxConnections);
  assert.ok(pg.reservedConnections >= 20);
  assert.equal(bounce.poolMode, "transaction");
  assert.equal(bounce.maxPreparedStatements, 0);
  assert.ok(bounce.defaultPoolSize + bounce.reservePoolSize <= bounce.maxDbConnections);
  assert.ok(bounce.maxDbClientConnections >= bounce.maxDbConnections);
  assert.ok(bounce.maxUserClientConnections >= bounce.maxUserConnections);
  assert.ok(bounce.queryWaitTimeoutSeconds > 0 && bounce.queryWaitTimeoutSeconds <= 30);
  const estimatedFd = bounce.maxClientConn + bounce.maxDbConnections + 64;
  assert.ok(budget.services.pgbouncer.limitNoFile >= estimatedFd * 2);
});

test("G2 磁盘全量分配并保留未使用空间", () => {
  const disks = Object.values(budget.diskGB);
  assert.equal(sum(disks), budget.target.diskGB);
  assert.equal(budget.target.diskGB, 100);
  assert.ok(budget.diskGB.unallocatedSafetyReserve >= 20);
  assert.ok(budget.diskGB.postgresqlWalAndTemp <= budget.diskGB.postgresqlData);
});

test("G2 并发、队列、Redis 客户端和 CPU 均有界", () => {
  for (const [name, value] of Object.entries(budget.concurrency)) {
    assert.ok(Number.isInteger(value) && value > 0 && value <= 10000, `${name} 必须是有界整数`);
  }
  assert.equal(budget.go.goMaxProcs, budget.target.cpuCores);
  assert.ok(budget.redis.maxClients <= 128);
  assert.ok(budget.redis.maxMemoryClientsPercent > 0 && budget.redis.maxMemoryClientsPercent <= 20);
  assert.equal(budget.redis.rdbEnabled, false);
  assert.equal(budget.redis.aofEnabled, false);
  for (const [name, service] of Object.entries(budget.services)) {
    assert.ok(service.cpuWeight > 0 && service.cpuWeight <= 10000, `${name} CPUWeight 非法`);
    assert.ok(service.ioWeight > 0 && service.ioWeight <= 10000, `${name} IOWeight 非法`);
  }
  assert.equal(budget.status, "design_validated_native_pending");
});
