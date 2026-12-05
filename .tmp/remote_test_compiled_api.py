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

# Copy api_noinline to production path
run(c, "cp /tmp/api_noinline /data/Aggrelay/bin/aggrelay-api && chmod 0755 /data/Aggrelay/bin/aggrelay-api && ls -lh /data/Aggrelay/bin/aggrelay-api && file /data/Aggrelay/bin/aggrelay-api", timeout=5)

# Test run!
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 8 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

# If it starts listening, curl health
run(c, "sleep 1; curl -fsS http://127.0.0.1:18080/healthz 2>&1; echo health_exit=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1:18080/readyz 2>&1; echo ready_exit=$?", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
