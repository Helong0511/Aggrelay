// 高优先级修复验收矩阵门禁：锁死 Webhook / 上传 / MFA / Outbox / 迁移 /
// 文件中心 / 前端幂等 / 权限 / metrics / 供应链的关键通过条件。
import test from "node:test";
import assert from "node:assert/strict";
import { readFile, access } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const read = (relative) => readFile(path.join(root, relative), "utf8");
const exists = async (relative) => {
  try { await access(path.join(root, relative)); return true; } catch { return false; }
};

const [
  webhookGo, webhookTest, webhooksAPITest,
  uploadStore, uploadCleanup, uploadCleanupTest, uploadAPI,
  userxStore, userxStoreTest, mfaChallengeTest, migration0020,
  eventStore, eventFencingTest, eventWorker,
  migrateGo, filemetaGo, filesAPI, filesAPITest,
  requestJs, filesVue, nginxTLS, supplyChain, retentionGo,
] = await Promise.all([
  read("internal/webhook/webhook.go"),
  read("internal/webhook/webhook_test.go"),
  read("internal/api/webhooks_test.go"),
  read("internal/upload/store.go"),
  read("internal/upload/cleanup.go"),
  read("internal/upload/cleanup_test.go"),
  read("internal/api/uploads.go"),
  read("internal/userx/store.go"),
  read("internal/userx/store_test.go"),
  read("internal/userx/mfa_challenge_test.go"),
  read("deploy/migrations/0020_mfa_challenge_jtis.sql"),
  read("internal/event/store.go"),
  read("internal/event/store_fencing_test.go"),
  read("internal/event/worker.go"),
  read("internal/migrate/migrate.go"),
  read("internal/filemeta/filemeta.go"),
  read("internal/api/files.go"),
  read("internal/api/files_test.go"),
  read("web/src/utils/request.js"),
  read("web/src/views/Files.vue"),
  read("deploy/nginx/aggrelay-tls.conf.template"),
  read("tests/gates/supply-chain.test.mjs"),
  read("internal/fileretention/retention.go"),
]);

test("验收-Webhook：HMAC 绑定 event_type/version，篡改必败", () => {
  assert.match(webhookGo, /event_type.*event_version|eventType.*eventVersion/);
  assert.match(webhookGo, /signPayload\(/);
  assert.match(webhookTest, /TestVerifyRejectsTamperedEventTypeOrVersion/);
  assert.match(webhookTest, /缺少 event_type\/version 的旧签名应被拒绝/);
});

test("验收-Webhook：过期时间戳拒签；重复回调走去重", () => {
  assert.match(webhookTest, /TestVerifyRejectsStaleTimestamp/);
  assert.match(webhooksAPITest, /TestWebhookReceiveDuplicateReturnsOK|duplicate/);
});

test("验收-上传：先抢占过期再删分片；过期会话不可再登记分片", () => {
  assert.match(uploadCleanup, /MarkExpired[\s\S]*RemoveChunks/);
  assert.match(uploadCleanupTest, /TestCleanupOnceMarksBeforeRemovingChunks/);
  assert.match(uploadCleanupTest, /TestCleanupOnceSkipsChunkDeleteWhenClaimLost/);
  assert.match(uploadStore, /status = 'uploading' AND expires_at > now\(\)/);
  assert.match(uploadStore, /ErrExpired/);
  assert.match(uploadAPI, /writeSessionError/);
});

test("验收-上传：Complete 并发只允许一个 BeginMerge", async () => {
  assert.match(uploadStore, /FOR UPDATE/);
  assert.match(uploadStore, /status = 'uploading'/);
  assert.ok(await exists("internal/upload/integration_test.go"));
  const integration = await read("internal/upload/integration_test.go");
  assert.match(integration, /TestIntegrationBeginMergeSerializes/);
});

test("验收-MFA：已用 jti 全量落库，不只覆盖最后一次", () => {
  assert.match(migration0020, /user_mfa_challenge_jtis/);
  assert.match(userxStore, /INSERT INTO user_mfa_challenge_jtis/);
  assert.match(userxStore, /SELECT EXISTS\([\s\S]*user_mfa_challenge_jtis/);
  assert.match(userxStoreTest, /TestVerifyLoginMFARejectsReusedChallenge/);
  assert.match(mfaChallengeTest, /TestVerifyLoginMFARejectsPreviouslyUsedDistinctJTI/);
});

test("验收-Outbox：Mark* 必须带 locked_until fencing", () => {
  assert.match(eventStore, /locked_until = \$2::timestamptz|locked_until = \$5::timestamptz/);
  assert.match(eventWorker, /leaseFence/);
  assert.match(eventFencingTest, /TestMarkDeliveredRejectsStaleLeaseToken/);
  assert.match(eventFencingTest, /TestMarkFailedRejectsStaleLeaseToken/);
});

test("验收-迁移：跨进程 advisory lock 串行化", async () => {
  assert.match(migrateGo, /pg_advisory_lock/);
  assert.match(migrateGo, /migrateLockID/);
  assert.match(migrateGo, /db\.Conn\(ctx\)/);
  const migrateTest = await read("internal/migrate/migrate_test.go");
  assert.match(migrateTest, /TestRunnerSerializesWithAdvisoryLock/);
});

test("验收-文件中心：恢复与清理共用文件级锁；跨租户不泄露", () => {
  assert.match(filemetaGo, /pg_advisory_lock/);
  assert.match(filemetaGo, /PurgeOne/);
  assert.match(filemetaGo, /ErrObjectMissing/);
  assert.match(retentionGo, /PurgeOne\(/);
  assert.match(filesAPI, /ErrObjectMissing/);
  assert.match(filesAPITest, /TestDownloadRejectsCrossTenantAndMissing/);
  assert.match(filesAPITest, /TestDeleteRejectsCrossTenantAndMissing/);
  assert.match(filesAPITest, /TestRestoreRejectsCrossTenantAndMissing/);
});

test("验收-前端：下载路径对齐后端；显式幂等键不被覆盖", () => {
  assert.match(filesVue, /\/api\/v1\/files\/\$\{row\.id\}`/);
  assert.ok(!/\/content`/.test(filesVue), "前端不得再请求已废弃的 /content 路径");
  assert.match(requestJs, /Idempotency-Key/);
  assert.match(requestJs, /if \(!existing\)/);
  assert.match(requestJs, /不得覆盖/);
});

test("验收-部署：公网 metrics 404；供应链门禁含篡改失败断言", () => {
  assert.match(nginxTLS, /location\s+=\s+\/metrics\s*\{\s*return\s+404;/s);
  assert.match(supplyChain, /G10-08/);
  assert.match(supplyChain, /带外信任锚真实拦截/);
});
