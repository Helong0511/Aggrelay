import test from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const budget = JSON.parse(await readFile(path.join(root, "configs/resource-budget.json"), "utf8"));
const read = (relative) => readFile(path.join(root, relative), "utf8");

function assignments(text) {
  const result = {};
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith("#") || line.startsWith(";") || line.startsWith("[")) continue;
    const match = line.match(/^([A-Za-z0-9_.-]+)\s*=\s*(.*?)\s*(?:[#;].*)?$/);
    if (match) result[match[1]] = match[2].replace(/^['"]|['"]$/g, "");
  }
  return result;
}

function redisSettings(text) {
  const result = {};
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const [key, ...rest] = line.split(/\s+/);
    result[key] = rest.join(" ");
  }
  return result;
}

test("阶段3 PostgreSQL 模板与预算一致", async () => {
  const config = assignments(await read("deploy/postgresql/postgresql.conf.template"));
  const pg = budget.postgresql;
  assert.equal(config.max_connections, String(pg.maxConnections));
  assert.equal(config.shared_buffers, `${pg.sharedBuffersMiB / 1024}GB`);
  assert.equal(config.effective_cache_size, `${pg.effectiveCacheSizeMiB / 1024}GB`);
  assert.equal(config.work_mem, `${pg.workMemMiB}MB`);
  assert.equal(config.maintenance_work_mem, `${pg.maintenanceWorkMemMiB}MB`);
  assert.equal(config.max_worker_processes, String(pg.maxWorkerProcesses));
  assert.equal(config.max_parallel_workers, String(pg.maxParallelWorkers));
  assert.equal(config.max_parallel_workers_per_gather, String(pg.maxParallelWorkersPerGather));
  assert.equal(config.listen_addresses, "127.0.0.1");
  assert.equal(config.client_encoding, "UTF8");
  assert.equal(config.log_timezone, "UTC");
});

test("阶段3 PgBouncer 模板使用事务池和有限等待", async () => {
  const config = assignments(await read("deploy/pgbouncer/pgbouncer.ini.template"));
  const bounce = budget.pgbouncer;
  assert.equal(config.pool_mode, bounce.poolMode);
  for (const [key, value] of [
    ["max_client_conn", bounce.maxClientConn],
    ["default_pool_size", bounce.defaultPoolSize],
    ["max_db_connections", bounce.maxDbConnections],
    ["max_db_client_connections", bounce.maxDbClientConnections],
    ["max_user_connections", bounce.maxUserConnections],
    ["max_user_client_connections", bounce.maxUserClientConnections],
    ["reserve_pool_size", bounce.reservePoolSize],
    ["reserve_pool_timeout", bounce.reservePoolTimeoutSeconds],
    ["query_wait_timeout", bounce.queryWaitTimeoutSeconds],
    ["idle_transaction_timeout", bounce.idleTransactionTimeoutSeconds],
    ["server_idle_timeout", bounce.serverIdleTimeoutSeconds],
    ["server_lifetime", bounce.serverLifetimeSeconds],
    ["client_idle_timeout", bounce.clientIdleTimeoutSeconds],
    ["server_connect_timeout", bounce.serverConnectTimeoutSeconds],
    ["server_login_retry", bounce.serverLoginRetrySeconds],
    ["max_prepared_statements", bounce.maxPreparedStatements]
  ]) assert.equal(config[key], String(value), key);
  assert.equal(config.listen_addr, "127.0.0.1");
  assert.equal(config.auth_type, "scram-sha-256");
  const users = await read("deploy/pgbouncer/userlist.txt.example");
  assert.match(users, /REPLACE_WITH_SCRAM_SHA_256_VERIFIER/);
  assert.ok(!/SCRAM-SHA-256\$[0-9]+:/.test(users), "示例不得包含真实 SCRAM verifier");
});

test("阶段3 Redis 模板限制内存、客户端和持久化", async () => {
  const config = redisSettings(await read("deploy/redis/aggrelay-redis.conf.template"));
  const redis = budget.redis;
  assert.equal(config.maxmemory, `${redis.maxMemoryMiB}mb`);
  assert.equal(config["maxmemory-policy"], redis.maxMemoryPolicy);
  assert.equal(config.maxclients, String(redis.maxClients));
  assert.equal(config["maxmemory-clients"], `${redis.maxMemoryClientsPercent}%`);
  assert.equal(config.save, '""');
  assert.equal(config.appendonly, "no");
  assert.equal(config.bind, "127.0.0.1");
  assert.equal(config["protected-mode"], "yes");
  const acl = await read("deploy/redis/aggrelay-users.acl.example");
  assert.match(acl, /^user default off$/m);
  assert.match(acl, /REPLACE_WITH_GENERATED_APP_PASSWORD/);
  assert.ok(!/allkeys|allcommands/i.test(acl), "应用 ACL 不得使用全量键或全命令权限");
});

test("阶段3 systemd 资源值与预算一致", async () => {
  const files = {
    postgresql: "deploy/systemd/postgresql@16-main.service.d/30-aggrelay-resources.conf",
    pgbouncer: "deploy/systemd/pgbouncer.service.d/30-aggrelay-resources.conf",
    redis: "deploy/systemd/aggrelay-redis.service",
    nginx: "deploy/systemd/nginx.service.d/30-aggrelay-resources.conf",
    go: "deploy/systemd/aggrelay-go.service"
  };
  for (const [name, relative] of Object.entries(files)) {
    const config = assignments(await read(relative));
    const service = budget.services[name];
    assert.equal(config.MemoryHigh, `${service.memoryHighMiB}M`, `${name} MemoryHigh`);
    assert.equal(config.MemoryMax, `${service.memoryMaxMiB}M`, `${name} MemoryMax`);
    assert.equal(config.CPUWeight, String(service.cpuWeight), `${name} CPUWeight`);
    assert.equal(config.IOWeight, String(service.ioWeight), `${name} IOWeight`);
    assert.equal(config.TasksMax, String(service.tasksMax), `${name} TasksMax`);
    assert.equal(config.LimitNOFILE, String(service.limitNoFile), `${name} LimitNOFILE`);
  }
  const go = assignments(await read(files.go));
  assert.equal(go.Environment, "GOMEMLIMIT=1024MiB", "最后一个 Environment 应为 GOMEMLIMIT");
  assert.match(await read(files.go), /Environment=GOMAXPROCS=4/);
  assert.equal(go.EnvironmentFile, "/etc/aggrelay/aggrelay.env", "秘密必须经受控环境文件注入");
  assert.equal(go.WorkingDirectory, "/data/Aggrelay", "部署根目录");
  assert.equal(go.ExecStart, "/data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml");
  assert.equal(go.ReadWritePaths, "/data/Aggrelay", "日志统一落在部署根 logs/ 下");
  assert.match(await read(files.go), /StandardOutput=append:\/data\/Aggrelay\/logs\/app\/service\.stdout\.log/);
  assert.match(await read(files.go), /StandardError=append:\/data\/Aggrelay\/logs\/app\/service\.stderr\.log/);
  assert.ok(!/LogsDirectory=aggrelay/.test(await read(files.go)), "不得再依赖 /var/log/aggrelay");
  assert.equal(go.StateDirectory, undefined, "不再声明 /var/lib/aggrelay");

  const redisUnit = await read(files.redis);
  assert.match(redisUnit, /ReadWritePaths=.*\/data\/Aggrelay\/logs\/redis/);
  const redisConf = await read("deploy/redis/aggrelay-redis.conf.template");
  assert.match(redisConf, /logfile \/data\/Aggrelay\/logs\/redis\/aggrelay-redis\.log/);
  const pgbouncer = await read("deploy/pgbouncer/pgbouncer.ini.template");
  assert.match(pgbouncer, /logfile = \/data\/Aggrelay\/logs\/pgbouncer\/pgbouncer\.log/);
  const pgConf = await read("deploy/postgresql/postgresql.conf.template");
  assert.match(pgConf, /log_directory = '\/data\/Aggrelay\/logs\/postgres'/);
});

test("阶段3 Nginx 内网入口限制请求并转发到 API，公网 HTTPS 模板完整", async () => {
  const nginx = await read("deploy/nginx/nginx.conf.template");
  assert.match(nginx, /worker_rlimit_nofile\s+8192;/);
  assert.match(nginx, /listen\s+127\.0\.0\.1:8080;/);
  assert.match(nginx, /client_max_body_size\s+100m;/);
  assert.match(nginx, /client_header_timeout\s+10s;/);
  assert.match(nginx, /proxy_pass\s+http:\/\/127\.0\.0\.1:18080;/);
  assert.match(nginx, /proxy_read_timeout\s+300s;/);
  assert.match(nginx, /include\s+\/etc\/nginx\/conf\.d\/\*\.conf;/);
  assert.match(nginx, /access_log \/data\/Aggrelay\/logs\/nginx\/access\.log/);
  assert.match(nginx, /error_log \/data\/Aggrelay\/logs\/nginx\/error\.log/);
  assert.ok(!/listen\s+(?:0\.0\.0\.0|\[::\]):/.test(nginx), "模板不得直接暴露公网");
  assert.ok(!/autoindex\s+on/.test(nginx));

  const tls = await read("deploy/nginx/aggrelay-tls.conf.template");
  assert.match(tls, /access_log \/data\/Aggrelay\/logs\/nginx\/tls_access\.log/);
  assert.match(tls, /listen\s+80;/);
  assert.match(tls, /return\s+301\s+https:\/\/\$host\$request_uri;/);
  assert.match(tls, /listen\s+443\s+ssl;/);
  assert.match(tls, /ssl_certificate\s+\/etc\/aggrelay\/tls\/fullchain\.pem;/);
  assert.match(tls, /ssl_certificate_key\s+\/etc\/aggrelay\/tls\/privkey\.pem;/);
  assert.match(tls, /ssl_protocols\s+TLSv1\.2\s+TLSv1\.3;/);
  assert.match(tls, /client_max_body_size\s+100m;/);
  assert.match(tls, /location\s+\/api\//);
  assert.match(tls, /location\s+=\s+\/healthz/);
  assert.match(tls, /location\s+=\s+\/metrics\s*\{\s*return\s+404;/s);
  assert.match(tls, /location\s+=\s+\/readyz\s*\{\s*return\s+404;/s);
  assert.match(tls, /root\s+\/var\/www\/aggrelay;/);
  assert.match(tls, /proxy_pass\s+http:\/\/127\.0\.0\.1:18080;/);
  assert.match(tls, /proxy_read_timeout\s+300s;/);
  assert.match(tls, /Strict-Transport-Security/);
  assert.match(tls, /X-Content-Type-Options\s+"nosniff"/);
  assert.match(tls, /X-Frame-Options\s+"DENY"/);
  assert.match(tls, /\$request_method\s+\$uri\s+\$server_protocol/);
  assert.match(tls, /REPLACE_WITH_PUBLIC_HOSTNAME/);
});

test("阶段3 部署模板不包含私钥、真实令牌或 Docker 入口", async () => {
  for (const relative of [
    "deploy/postgresql/postgresql.conf.template",
    "deploy/pgbouncer/pgbouncer.ini.template",
    "deploy/pgbouncer/userlist.txt.example",
    "deploy/redis/aggrelay-redis.conf.template",
    "deploy/redis/aggrelay-users.acl.example",
    "deploy/systemd/aggrelay-go.service",
    "deploy/nginx/nginx.conf.template",
    "deploy/nginx/aggrelay-tls.conf.template"
  ]) {
    const text = await read(relative);
    assert.ok(!/-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/.test(text), relative);
    assert.ok(!/\b(?:ghp|github_pat)_[A-Za-z0-9_]{20,}\b/.test(text), relative);
    assert.ok(!/\b(?:docker|docker-compose)\b/i.test(text), relative);
  }
});
