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

# Create logs dir that config.yaml expects
run(c, "mkdir -p /data/Aggrelay/logs && chown -R aggrelay:aggrelay /data/Aggrelay/logs && chmod 0755 /data/Aggrelay/logs && ls -la /data/Aggrelay/", timeout=5)

# Also ensure all /data/Aggrelay is owned by aggrelay
run(c, "chown -R aggrelay:aggrelay /data/Aggrelay && ls -la /data/Aggrelay/", timeout=5)

# Verify aggrelay user can access config + logs
run(c, "sudo -u aggrelay bash -c 'cat /etc/aggrelay/config.yaml | head -5 && touch /data/Aggrelay/logs/test && echo OK'", timeout=5)

# Start!
run(c, "rm -f /var/log/aggrelay/*.log && systemctl daemon-reload && systemctl start aggrelay-go.service 2>&1; sleep 6; systemctl is-active aggrelay-go.service", timeout=20)
run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz=$?", timeout=5)
run(c, "cat /var/log/aggrelay/aggrelay.err.log 2>&1; echo ---; cat /var/log/aggrelay/aggrelay.log 2>&1 | tail -20", timeout=5)
run(c, "ps aux | grep aggrelay-api | grep -v grep", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
