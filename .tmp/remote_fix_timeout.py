import paramiko, sys, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

def write_file(c, path, content):
    b64 = base64.b64encode(content.encode()).decode()
    run(c, f"echo '{b64}' | base64 -d > {path}", timeout=10)

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Fix Timeout: go-zero HTTP Timeout max is 30000ms
# Long uploads are controlled by handler context, not framework Timeout
config_yaml = """# Aggrelay production config - Alibaba Cloud Linux 3 (减半预算)
Name: aggrelay-api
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
  Username: aggrelay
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

write_file(c, "/etc/aggrelay/config.yaml", config_yaml)
run(c, "chown root:root /etc/aggrelay/config.yaml && chmod 0600 /etc/aggrelay/config.yaml", timeout=5)

# Run migration
run(c, "source /etc/aggrelay/aggrelay.env && /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml 2>&1", timeout=120)

# Verify
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c '\\dt' 2>&1", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
