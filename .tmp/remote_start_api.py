import paramiko, sys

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

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Step 1: Copy migrations dir to /data/Aggrelay/ for future use
run(c, "mkdir -p /data/Aggrelay/deploy && cp -r /tmp/Aggrelay/deploy/migrations /data/Aggrelay/deploy/ && chmod -R 0755 /data/Aggrelay/deploy/migrations && ls /data/Aggrelay/deploy/migrations/ | wc -l", timeout=10)

# Step 2: Verify systemd unit
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify_exit=$?", timeout=10)
run(c, "cat /etc/systemd/system/aggrelay-go.service", timeout=5)

# Step 3: Daemon-reload + enable + start
run(c, "systemctl daemon-reload && systemctl enable aggrelay-go.service 2>&1", timeout=10)
run(c, "systemctl restart aggrelay-go.service 2>&1; sleep 4; systemctl is-active aggrelay-go.service 2>&1", timeout=15)

# Step 4: Check logs if failed
run(c, "journalctl -u aggrelay-go.service --no-pager -n 30 2>&1", timeout=10)

# Step 5: Health check
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo exit=$?", timeout=10)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo exit=$?", timeout=10)
run(c, "curl -fsS http://127.0.0.1:18080/metrics 2>&1 | head -20; echo exit=$?", timeout=10)

c.close()
print("\n=== API STARTED ===", flush=True)
