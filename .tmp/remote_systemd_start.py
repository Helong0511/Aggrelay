import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Kill manual API
run(c, "pkill -9 aggrelay-api 2>/dev/null; sleep 2; ps aux | grep aggrelay | grep -v grep || echo 'all_killed'", timeout=10)

# systemd verify + daemon-reload
run(c, "systemd-analyze verify /etc/systemd/system/aggrelay-go.service 2>&1; echo verify_exit=$?", timeout=10)
run(c, "systemctl daemon-reload && systemctl enable aggrelay-go.service 2>&1", timeout=10)

# Start API
run(c, "systemctl start aggrelay-go.service 2>&1; sleep 4; systemctl is-active aggrelay-go.service 2>&1", timeout=15)

# Check health
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)

# Journal
run(c, "journalctl -u aggrelay-go.service --no-pager -n 10 2>&1", timeout=5)

# Nginx config and start
run(c, "systemctl enable nginx.service && nginx -t 2>&1 && systemctl start nginx.service 2>&1; sleep 1; systemctl is-active nginx.service 2>&1", timeout=15)
run(c, "curl -fsS http://127.0.0.1:8080/healthz 2>&1; echo nginx_hz=$?", timeout=5)
run(c, "ss -tlnp | grep -E '18080|8080'", timeout=5)

c.close()
print("\n=== SERVICE UP ===", flush=True)
