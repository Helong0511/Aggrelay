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

# Show full panic (head + grep for aggrelay)
run(c, "head -80 /tmp/api.err 2>&1", timeout=5)
run(c, "grep -n 'aggrelay\\|panic\\|SIGSEGV\\|nil pointer\\|commands.go' /tmp/api.err 2>&1 | head -30", timeout=5)

# Check what Go API tries to connect - maybe Redis config issue
run(c, "grep -A5 'Redis' /etc/aggrelay/config.yaml", timeout=5)

# Check if config has correct Redis username
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1 | head -30", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
