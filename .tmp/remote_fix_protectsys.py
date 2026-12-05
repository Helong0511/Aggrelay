import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:200]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-3000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Stop restart storm
run(c, "systemctl stop aggrelay-go.service && systemctl reset-failed", timeout=5)

# Check aggrelay.env content - NO export keyword!
run(c, "cat -A /etc/aggrelay/aggrelay.env", timeout=5)

# Test source as aggrelay user - simpler test
run(c, "sudo -u aggrelay bash -c 'source /etc/aggrelay/aggrelay.env; echo DB=[$AGGRELAY_DB_PASSWORD]; echo REDIS=[$AGGRELAY_REDIS_PASSWORD]'", timeout=5)

# The ProtectSystem=full blocks /etc/aggrelay from being read!
# Fix unit: add /etc/aggrelay to ReadWritePaths OR remove ProtectSystem
# Simplest: add ReadWritePaths=/etc/aggrelay
new_unit = """[Unit]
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
ReadWritePaths=/data/Aggrelay /var/log/aggrelay /etc/aggrelay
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

# Write new unit via python
sftp = c.open_sftp()
with sftp.open('/etc/systemd/system/aggrelay-go.service', 'w') as f:
    f.write(new_unit)
sftp.close()

run(c, "cat /etc/systemd/system/aggrelay-go.service | head -20", timeout=5)
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify=$?", timeout=10)

# Start!
run(c, "systemctl daemon-reload && systemctl start aggrelay-go.service 2>&1; sleep 6; systemctl is-active aggrelay-go.service", timeout=20)
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)
run(c, "journalctl -u aggrelay-go.service --no-pager -n 20 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
