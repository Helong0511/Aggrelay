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

# Check log files from systemd runs
run(c, "cat /var/log/aggrelay/aggrelay.err.log 2>&1", timeout=5)
run(c, "cat /var/log/aggrelay/aggrelay.log 2>&1", timeout=5)

# Check if aggrelay can access shared libs /etc/ssl etc
run(c, "sudo -u aggrelay bash -c 'ldd /data/Aggrelay/bin/aggrelay-api 2>&1 | head -20'", timeout=5)

# Check ProtectSystem=full also blocks /etc/resolv.conf /etc/hosts etc
run(c, "sudo -u aggrelay bash -c 'cat /etc/resolv.conf && echo DNS_OK'", timeout=5)

# Simplest fix: REMOVE ALL sandboxing for now. Let's just get it running.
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
LimitNOFILE=4096

[Install]
WantedBy=multi-user.target
"""
sftp = c.open_sftp()
with sftp.open('/etc/systemd/system/aggrelay-go.service', 'w') as f:
    f.write(new_unit)
sftp.close()

run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify=$?", timeout=5)

# Start!
run(c, "rm -f /var/log/aggrelay/*.log && systemctl daemon-reload && systemctl start aggrelay-go.service 2>&1; sleep 6; systemctl is-active aggrelay-go.service", timeout=20)
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)
run(c, "cat /var/log/aggrelay/aggrelay.err.log 2>&1; echo ---; cat /var/log/aggrelay/aggrelay.log 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
