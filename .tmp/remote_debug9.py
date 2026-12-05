import paramiko, sys, base64, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

def write_file(c, path, content):
    b64 = base64.b64encode(content.encode()).decode()
    run(c, f"echo '{b64}' | base64 -d > {path}", timeout=10)

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Generate core dump for analysis
run(c, "ulimit -c unlimited && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=10)

# Check core dump
run(c, "ls -la /data/Aggrelay/core* 2>&1; ls -la /core* 2>&1; find / -name 'core*' -mmin -5 2>/dev/null | head -5", timeout=15)

# Let's check: is the panic really in init? Let's look at go-zero core/stores/redis init
run(c, "cat /root/go/pkg/mod/github.com/zeromicro/go-zero@v1.10.3/core/stores/redis/redislock.go | head -60", timeout=5)

# Let's also check if go-zero itself has any redis init
run(c, "grep -rn 'init()' /root/go/pkg/mod/github.com/zeromicro/go-zero@v1.10.3/core/stores/ 2>&1", timeout=5)

# Most importantly - let's try setting REDIS_PASSWORD to empty AND Redis.Username to empty
# to see if it's specifically the Redis auth code path
config_yaml_no_redis = """Name: aggrelay-api
Host: 127.0.0.1
Port: 18080
Mode: pro
Timeout: 30000
MaxConns: 64
MaxBytes: 104857600
CpuThreshold: 900

Log:
  Level: info
  Mode: file
  Encoding: json

Database:
  Host: 127.0.0.1
  Port: 5432
  Name: aggrelay
  User: aggrelay
  PasswordEnv: AGGRELAY_DB_PASSWORD
  SSLMode: disable
  MaxOpenConns: 10
  MaxIdleConns: 5
  ConnMaxLifetimeSeconds: 1800
  ConnMaxIdleTimeSeconds: 300
  ConnectTimeoutMs: 3000

Redis:
  Host: 127.0.0.1
  Port: 6379
  Username: ""
  PasswordEnv: AGGRELAY_REDIS_PASSWORD
  DialTimeoutMs: 1000
  ReadTimeoutMs: 1000
  WriteTimeoutMs: 1000
  MaxConcurrent: 32

App:
  ReadHeaderTimeoutMs: 5000
  IdleTimeoutMs: 60000
  MaxHeaderBytes: 32768
  ShutdownTimeoutMs: 25000
  MaxInFlight: 32

Auth:
  JWTSecretEnv: AGGRELAY_JWT_SECRET
  JWTIssuer: aggrelay-api
  JWTAudience: aggrelay-web
  JWTTTLMinutes: 60

RateLimit:
  LoginPerSecond: 5
  LoginBurst: 10
  MaxKeys: 5000

FileStorage:
  RootDir: /data/Aggrelay/files
  MaxUploadBytes: 104857600
  PurgeRetentionHours: 168
  PurgeIntervalMinutes: 60
  ChunkSizeBytes: 8388608
  UploadSessionTTLHours: 24
  UploadCleanupIntervalMinutes: 60

Webhook:
  SecretEnv: AGGRELAY_WEBHOOK_SECRET
  TimestampToleranceSeconds: 300

EventWorker:
  PollIntervalMs: 1000
  BatchSize: 10
  LeaseSeconds: 60
  MaxAttempts: 10
  BackoffBaseSeconds: 1
  BackoffMaxSeconds: 3600
"""

write_file(c, "/tmp/config_noredis.yaml", config_yaml_no_redis)
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD=''; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /tmp/config_noredis.yaml 2>&1; echo exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
