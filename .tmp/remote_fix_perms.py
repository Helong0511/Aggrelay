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

# Fix permissions: aggrelay.env and config.yaml need to be readable by aggrelay group/user
run(c, "chown root:aggrelay /etc/aggrelay/aggrelay.env && chmod 0640 /etc/aggrelay/aggrelay.env && ls -la /etc/aggrelay/", timeout=5)
run(c, "chown root:aggrelay /etc/aggrelay/config.yaml && chmod 0640 /etc/aggrelay/config.yaml && ls -la /etc/aggrelay/", timeout=5)

# Verify aggrelay user can read
run(c, "sudo -u aggrelay bash -c 'source /etc/aggrelay/aggrelay.env && echo DB=$AGGRELAY_DB_PASSWORD && echo OK'", timeout=5)

# Enable and start
run(c, "systemctl daemon-reload && systemctl enable aggrelay-go.service && systemctl start aggrelay-go.service", timeout=15)
import time; time.sleep(4)
run(c, "systemctl is-active aggrelay-go.service; curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=10)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)

# Also fix Nginx - change port to 18081 since 8080 is taken by searxng
run(c, "cat /etc/nginx/nginx.conf | head -5", timeout=3)

c.close()
print("\n=== DONE ===", flush=True)
