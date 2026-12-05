import paramiko, sys, time

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# systemd unit (Ubuntu service names: postgresql@16-main, redis-server)
unit = """[Unit]
Description=Aggrelay Go API
After=network.target postgresql@16-main.service redis-server.service
Wants=postgresql@16-main.service redis-server.service

[Service]
Type=simple
User=aggrelay
Group=aggrelay
WorkingDirectory=/data/Aggrelay
ExecStart=/data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml
Restart=on-failure
RestartSec=5
EnvironmentFile=/etc/aggrelay/aggrelay.env
Environment=GOMEMLIMIT=384MiB
Environment=GOMAXPROCS=2
StandardOutput=append:/var/log/aggrelay/aggrelay.log
StandardError=append:/var/log/aggrelay/aggrelay.err.log
ReadWritePaths=/data/Aggrelay /var/log/aggrelay
NoNewPrivileges=yes
ProtectSystem=full
ProtectHome=yes
PrivateTmp=yes
MemoryHigh=512M
MemoryMax=768M
LimitNOFILE=8192

[Install]
WantedBy=multi-user.target
"""
sftp = c.open_sftp()
with sftp.open('/tmp/aggrelay-go.service', 'w') as f:
    f.write(unit)
sftp.close()
run(c, "sudo install -m 0644 /tmp/aggrelay-go.service /etc/systemd/system/aggrelay-go.service && sudo systemd-analyze verify aggrelay-go.service 2>&1; echo verify=$?", timeout=30)

# Migrations: dry-run then apply
mig = "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; cd /opt/Aggrelay/Aggrelay && /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dir deploy/migrations"
run(c, mig + " -dry-run' 2>&1 | tail -6", timeout=60)
run(c, mig + "' 2>&1 | tail -6", timeout=120)

# Start API
run(c, "sudo systemctl daemon-reload && sudo systemctl enable aggrelay-go 2>&1 | tail -1; sudo systemctl start aggrelay-go", timeout=30)
time.sleep(5)
run(c, "sudo systemctl is-active aggrelay-go; curl -fsS -m 5 http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=20)
run(c, "curl -fsS -m 5 http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=20)
run(c, "sudo journalctl -u aggrelay-go --no-pager -n 12 2>&1 | tail -12", timeout=20)

c.close()
print("\n=== API UP ===", flush=True)
