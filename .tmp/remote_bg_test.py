import paramiko, sys, time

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

# Run API in background
run(c, "pkill -9 aggrelay-api 2>/dev/null; sleep 1", timeout=5)
run(c, "rm -f /tmp/api.log /tmp/api.err; nohup bash -c 'export AGGRELAY_DB_PASSWORD=\"REPLACE_WITH_PROD_PASSWORD\"; export AGGRELAY_REDIS_PASSWORD=\"REPLACE_WITH_REDIS_PASSWORD\"; export AGGRELAY_JWT_SECRET=\"tempkey_32chars_long_enough_xxxxx\"; export AGGRELAY_WEBHOOK_SECRET=\"temp_webhook_secret_enough\"; cd /data/Aggrelay && /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml' > /tmp/api.log 2> /tmp/api.err & echo PID=$!", timeout=10)

# Wait and check
for i in range(6):
    time.sleep(3)
    print(f"\n--- Check {i+1} (after {3*(i+1)}s) ---", flush=True)
    run(c, "ps aux | grep aggrelay-api | grep -v grep || echo 'not_running'", timeout=5)
    run(c, "curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo hz_exit=$?", timeout=5)
    run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo rz_exit=$?", timeout=5)
    run(c, "cat /tmp/api.err 2>&1; cat /tmp/api.log 2>&1", timeout=5)

# Kill
run(c, "pkill -9 aggrelay-api 2>/dev/null; echo killed", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
