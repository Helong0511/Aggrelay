// G9 S4/L4 集群能力静态门禁。
// 校验共享对象存储、后台任务选主、读写分离、Nginx/systemd 多实例模板与分区模板
// 均已落地且 fail-fast 语义正确；不证明真实 S3 / PostgreSQL / Nginx 集群运行正确。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { appSources } from "./_app-sources.mjs";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

const appGo = await appSources();
const configGo = await read("internal/config/config.go");
const storageGo = await read("internal/storage/storage.go");
const objectGo = await read("internal/storage/object.go");
const coordinatorGo = await read("internal/coordinator/advisory.go");
const workflow = await read(".github/workflows/quality.yml");
const gatesDoc = await read("docs/standards/阶段门禁.md");

test("G9-01 共享对象存储适配器实现完整能力且已接入装配", async () => {
  assert.match(storageGo, /type FullStorage interface/);
  assert.match(storageGo, /_ FullStorage = \(\*LocalStorage\)\(nil\)/);
  assert.match(storageGo, /_ FullStorage = \(\*ObjectStorage\)\(nil\)/);
  for (const method of ["PutObject", "GetObject", "HeadObject", "DeleteObject", "MoveObject", "WalkObjects", "RemoveChunks", "PruneStaging"]) {
    assert.match(objectGo, new RegExp(`func \\(s \\*ObjectStorage\\) ${method}\\(`), `缺少 ${method}`);
  }
  assert.match(objectGo, /AWS4-HMAC-SHA256/, "必须使用 SigV4 签名，不得匿名访问对象存储");
  assert.match(objectGo, /ListObjectsV2|list-type/, "缺少对象枚举能力");
  assert.match(objectGo, /Range/, "下载必须保留断点续传能力");
  assert.match(appGo, /var fileStorage storage\.FullStorage/);
  assert.match(appGo, /storage\.NewObjectStorage\(objCfg\)/);
  assert.ok(await exists("internal/storage/object_test.go"), "缺少 httptest 契约测试");
});

test("G9-02 对象存储配置 fail-fast，凭据不写入配置", () => {
  assert.match(configGo, /type ObjectStorageConf struct/);
  assert.match(configGo, /func \(c ObjectStorageConf\) ValidateObjectStorage\(\)/);
  assert.match(configGo, /必须使用 https/);
  assert.match(configGo, /AccessKeyIDEnv/);
  assert.match(configGo, /SecretAccessKeyEnv/);
  assert.match(appGo, /os\.Getenv\(cfg\.ObjectStorage\.AccessKeyIDEnv\)/);
  assert.match(appGo, /ValidateObjectStorage\(\)/);
  // 不再以「S4 未实现」拒绝已落地的适配器。
  assert.ok(!/Storage=object 尚未实现/.test(appGo));
  assert.ok(!/pg-advisory 尚未实现/.test(appGo));
});

test("G9-03 后台任务选主使用会话级 advisory lock", async () => {
  assert.match(coordinatorGo, /pg_try_advisory_lock/);
  assert.match(coordinatorGo, /pg_advisory_unlock/);
  assert.match(coordinatorGo, /e\.db\.Conn\(ctx\)/, "必须在专用连接上持锁，不能用连接池轮换");
  assert.match(coordinatorGo, /func \(e \*LeaderElector\) LeaderContext\(/);
  assert.match(appGo, /coordinator\.ErrNotLeader/, "未取得领导权必须是正常分工而非启动失败");
  assert.match(appGo, /elector\.LeaderContext\(cleanupCtx/);
  assert.ok(await exists("internal/coordinator/advisory_test.go"));
});

test("G9-04 读写分离路由已建立，但键集游标列表强制走主库", () => {
  assert.match(appGo, /readDB = router\.Reader\(\)/);
  assert.match(appGo, /sqlDB = router\.Writer\(\)/);
  assert.match(appGo, /listDB = sqlDB/, "游标列表必须使用主库连接");
  assert.match(appGo, /api\.NewUserListHandler\(user\.NewPostgresStore\(listDB\)\)/);
  assert.match(appGo, /游标列表与所有写路径走主库/);
  assert.match(appGo, /复制延迟/, "必须说明为何不把连续翻页交给从库");
});

test("G9-05 Nginx upstream、多实例 systemd 与分区模板齐备", async () => {
  const upstream = await read("deploy/nginx/aggrelay-upstream.conf.template");
  assert.match(upstream, /upstream aggrelay_api/);
  assert.match(upstream, /least_conn/);
  assert.match(upstream, /keepalive 64/);
  assert.match(upstream, /max_fails=/, "开源版 Nginx 只能被动健康检查，必须配置失败摘除");
  const cluster = await read("deploy/nginx/nginx-cluster.conf.template");
  assert.match(cluster, /proxy_pass http:\/\/aggrelay_api/);
  assert.match(cluster, /include \/etc\/nginx\/conf\.d\/aggrelay-upstream\.conf/);
  assert.match(cluster, /proxy_next_upstream/);
  const unit = await read("deploy/systemd/aggrelay-go@.service");
  assert.match(unit, /config-%i\.yaml/, "多实例必须使用独立配置文件以区分监听端口");
  assert.match(unit, /NoNewPrivileges=true/, "集群模板不得丢失单机单元的安全加固项");
  assert.match(unit, /ProtectSystem=strict/);
  const partition = await read("deploy/migrations/0015_partitioning_template.sql.example");
  assert.match(partition, /模板文件，不可直接执行/);
  assert.match(partition, /PARTITION BY HASH \(tenant_id\)/);
  assert.match(partition, /PARTITION BY RANGE \(created_at\)/);
  assert.match(partition, /未验证边界/, "必须如实登记未在真实 PG 上验证");
  assert.ok(!(await exists("deploy/migrations/0015_partitioning_template.sql")), "分区模板不得作为可执行迁移被扫描");
});

test("G9-06 G9 已接入 CI 与阶段门禁文档", async () => {
  assert.match(workflow, /s4-cluster\.test\.mjs/);
  assert.match(gatesDoc, /G9/);
  assert.ok(await exists("docs/deployment/S4集群能力与部署模板.md"), "缺少 S4 部署说明");
});
