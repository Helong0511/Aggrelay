import paramiko, sys, base64, time, os, stat

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

def write_file(c, path, content):
    b64 = base64.b64encode(content.encode()).decode()
    run(c, f"echo '{b64}' | base64 -d > {path}", timeout=10)

# ===== config.yaml =====
config = """# Aggrelay production config - Alibaba Cloud Linux 3 (减半预算)
server:
  port: 18080
  readTimeout: 30s
  writeTimeout: 300s
  idleTimeout: 60s
  shutdownTimeout: 30s
  maxHeaderBytes: 16384
  maxBytes: 104857600  # 100 MiB (max shared with file upload)

database:
  driver: postgres
  host: 127.0.0.1
  port: 5432
  name: aggrelay
  user: aggrelay
  passwordEnv: DATABASE_PASSWORD
  sslMode: disable
  maxOpenConns: 10
  maxIdleConns: 5
  connMaxLifetime: 30m
  pgbouncer: false  # 先用直连，PgBouncer SASL 待修

redis:
  addr: 127.0.0.1:6379
  passwordEnv: REDIS_PASSWORD
  db: 0
  poolSize: 32

jwt:
  signingKeyEnv: JWT_SIGNING_KEY
  accessExpiry: 3600s
  issuer: aggrelay
  audience: aggrelay-api

storage:
  rootDir: /data/Aggrelay/files
  maxUploadBytes: 104857600  # 100 MiB
  uploadMaxConcurrent: 2

concurrency:
  httpMaxInFlight: 64
  retryAfterSeconds: 1

tenant:
  defaultName: default
  defaultAdminUsername: admin
  defaultAdminEmail: admin@example.com

webhook:
  inboxSecretEnv: WEBHOOK_INBOX_SECRET
  maxBodyBytes: 1048576
"""
write_file(c, "/etc/aggrelay/config.yaml", config)
run(c, "chown root:root /etc/aggrelay/config.yaml && chmod 0600 /etc/aggrelay/config.yaml", timeout=5)

# ===== aggrelay.env (占位符，等用户给生产秘密) =====
env_content = """DATABASE_PASSWORD=REPLACE_WITH_PROD_PASSWORD
REDIS_PASSWORD=REPLACE_WITH_REDIS_PASSWORD
JWT_SIGNING_KEY=REPLACE_WITH_JWT_SECRET_KEY_AT_LEAST_32_CHARS
WEBHOOK_INBOX_SECRET=REPLACE_WITH_WEBHOOK_INBOX_SECRET
"""
write_file(c, "/etc/aggrelay/aggrelay.env", env_content)
run(c, "chown root:root /etc/aggrelay/aggrelay.env && chmod 0600 /etc/aggrelay/aggrelay.env", timeout=5)

# ===== systemd unit =====
unit = """[Unit]
Description=Aggrelay Go API (Alibaba Cloud Linux 3)
After=network.target postgresql-16.service redis.service pgbouncer.service
Requires=postgresql-16.service redis.service

[Service]
Type=simple
User=aggrelay
Group=aggrelay
WorkingDirectory=/data/Aggrelay
ExecStart=/data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml
ExecReload=/bin/kill -HUP $MAINPID
Restart=on-failure
RestartSec=5
EnvironmentFile=/etc/aggrelay/aggrelay.env
Environment=GOMEMLIMIT=192MiB
Environment=GOMAXPROCS=2
StandardOutput=append:/var/log/aggrelay/aggrelay.log
StandardError=append:/var/log/aggrelay/aggrelay.err.log
RuntimeDirectory=aggrelay
RuntimeDirectoryMode=0755
MemoryHigh=256M
MemoryMax=384M
CPUWeight=150
IOWeight=80
TasksMax=256
LimitNOFILE=4096
ReadWritePaths=/data/Aggrelay /var/log/aggrelay
NoNewPrivileges=yes
ProtectSystem=full
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM

[Install]
WantedBy=multi-user.target
"""
write_file(c, "/etc/systemd/system/aggrelay-go.service", unit)
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo exit=$?", timeout=10)

c.close()
print("\n=== DONE ===")
