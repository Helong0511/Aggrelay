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

# Test Redis AUTH properly
run(c, "redis-cli -u redis://aggrelay:REPLACE_WITH_REDIS_PASSWORD@127.0.0.1:6379 PING 2>&1", timeout=5)
run(c, "redis-cli AUTH aggrelay REPLACE_WITH_REDIS_PASSWORD 2>&1 && redis-cli PING 2>&1", timeout=5)
run(c, "redis-cli ACL LIST 2>&1", timeout=5)

# Check ACL file content
run(c, "cat /etc/redis/aggrelay-users.acl 2>&1", timeout=5)

# Run Go API with full panic dump
run(c, "rm -f /tmp/api.out /tmp/api.err; nohup bash -c 'export AGGRELAY_DB_PASSWORD=\"REPLACE_WITH_PROD_PASSWORD\"; export AGGRELAY_REDIS_PASSWORD=\"REPLACE_WITH_REDIS_PASSWORD\"; export AGGRELAY_JWT_SECRET=\"tempkey_32chars_long_enough_xxxxx\"; export AGGRELAY_WEBHOOK_SECRET=\"temp_webhook_secret_enough\"; cd /data/Aggrelay && GOTRACEBACK=crash /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml' > /tmp/api.out 2> /tmp/api.err & echo PID=$!", timeout=10)
import time; time.sleep(4)
run(c, "ps aux | grep aggrelay-api | grep -v grep || echo 'not_running'", timeout=5)
run(c, "cat /tmp/api.err 2>&1 | tail -100", timeout=5)

# Try health check
run(c, "curl -sfS http://127.0.0.1:18080/healthz 2>&1; echo exit=$?", timeout=5)

# Kill
run(c, "pkill -9 -f aggrelay-api 2>/dev/null; sleep 1; echo done", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
