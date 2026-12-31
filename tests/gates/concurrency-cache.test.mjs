// G12 并发、锁、缓存一致性门禁。
// 覆盖：数据库锁与事务隔离、Redis 三大问题、双写/延迟双删/主从延迟、
// 分布式锁与连接客户端、安全边界。静态断言 + 真实执行的 Go 单测由 CI 分别承担。
// 边界：不连接真实 PostgreSQL / Redis / Sentinel，不证明生产并发行为。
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

const eventStore = await read("internal/event/store.go");
const uploadStore = await read("internal/upload/store.go");
const advisory = await read("internal/coordinator/advisory.go");
const redisLimiter = await read("internal/ratelimit/redis_limiter.go");
const client = await read("internal/cache/redis.go");
const guard = await read("internal/cache/guard.go");
const guardTest = await read("internal/cache/guard_test.go");
const appGo = await appSources();
const idempotency = await read("internal/idempotency/middleware.go");
const spec = await read("docs/standards/并发缓存与分页一致性规范.md");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");

test("G12-01 并发领取与状态流转使用行锁 / 唯一约束，避免重复与丢失更新", () => {
  assert.match(eventStore, /FOR UPDATE SKIP LOCKED/, "Outbox 多实例领取必须跳过已锁行");
  assert.match(eventStore, /locked_until = \$/, "Outbox Mark* 必须带租约 fencing");
  assert.match(uploadStore, /FOR UPDATE/, "上传会话状态流转必须加行锁");
  assert.match(uploadStore, /status = 'uploading' AND expires_at > now\(\)/,
    "登记分片必须拒绝过期会话");
  assert.match(advisory, /pg_try_advisory_lock/, "后台任务只能有一个 leader");
  assert.match(advisory, /e\.db\.Conn\(ctx\)/, "会话级锁必须绑定专用 *sql.Conn");
  assert.match(idempotency, /Claim\(/, "幂等占位必须以唯一约束原子领取");
  assert.ok(!/LOCK TABLE/i.test(eventStore + uploadStore), "业务路径禁止显式表锁");
});

test("G12-02 缓存穿透 / 击穿 / 雪崩三类防护组件齐备且有真实单元测试", async () => {
  assert.match(guard, /NullPlaceholder/, "缺少空值缓存（穿透）");
  assert.match(guard, /type Group struct/, "缺少 singleflight（击穿）");
  assert.match(guard, /JitteredTTL/, "缺少 TTL 抖动（雪崩）");
  assert.match(guard, /InvalidateAfterCommit/, "缺少提交后失效纪律");
  assert.match(guard, /延迟双删/, "必须写明延迟双删的局限，不得神化");
  assert.match(guardTest, /TestGroupCollapsesConcurrentMisses/);
  assert.match(guardTest, /TestJitteredTTLRangeAndBounds/);
  assert.match(guardTest, /TestInvalidateAfterCommitReportsEveryFailure/);
  assert.ok(await exists("internal/cache/guard.go"));
});

test("G12-03 Redis 键必须有 TTL，客户端有超时与有界连接，禁止永不过期大 key", () => {
  assert.match(redisLimiter, /PEXPIRE/, "限流键必须设置过期时间");
  assert.match(redisLimiter, /refillTTL/, "空闲键过期时间必须可推导");
  assert.match(client, /DialTimeout/);
  assert.match(client, /ReadTimeout/);
  assert.match(client, /WriteTimeout/);
  assert.match(client, /PoolSize/);
  assert.match(client, /MaxRetries:\s*1/, "重试必须有界，避免故障放大");
  assert.ok(!/MaxRetries:\s*-1/.test(client), "禁止无限重试");
});

test("G12-04 写主读从：连续游标翻页必须走主库，读副本不得承载列表", () => {
  assert.match(appGo, /listDB = sqlDB/, "游标列表必须绑定主库连接");
  assert.match(appGo, /NewUserListHandler\(user\.NewPostgresStore\(listDB\)\)/);
  assert.match(appGo, /复制延迟/, "必须解释为何不把游标列表交给从库");
  const listHandler = appGo.match(/NewUserListHandler\([^)]*\)/)?.[0] || "";
  assert.ok(!/readDB/.test(listHandler), "列表处理器不得注入读副本连接");
});

test("G12-05 规范逐项覆盖锁、隔离级别、Redis 与架构风险清单", () => {
  const terms = [
    "脏读", "幻读", "表锁", "行锁", "死锁", "隔离级别", "SELECT ... FOR UPDATE",
    "缓存穿透", "缓存击穿", "缓存雪崩", "双写不一致", "延迟双删", "主从延迟",
    "Sentinel", "脑裂", "分布式锁", "连接池", "TTL", "大 key", "限流",
    "分库分表", "ES", "PIT", "tie-breaker", "ZSET", "LRANGE"
  ];
  for (const term of terms) {
    assert.ok(spec.includes(term), `规范缺少「${term}」的处置说明`);
  }
  assert.match(spec, /READ COMMITTED/);
  assert.match(spec, /不保证强一致|不能保证一致性/);
});

test("G12-06 G12 已接入 CI 与阶段门禁规范", async () => {
  assert.match(workflow, /concurrency-cache\.test\.mjs/, "CI 未运行 G12");
  assert.match(gatesDoc, /## G12/, "阶段门禁规范未登记 G12");
  assert.ok(await exists("docs/reports/verification/20261206-并发缓存分页架构专项评估.md"));
});
