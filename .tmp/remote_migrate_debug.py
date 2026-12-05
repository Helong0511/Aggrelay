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

# Check migrate binary flags
run(c, "/data/Aggrelay/bin/aggrelay-migrate -h 2>&1 || /data/Aggrelay/bin/aggrelay-migrate --help 2>&1", timeout=10)

# Check source migrations dir
run(c, "ls -la /tmp/Aggrelay/deploy/migrations/ 2>&1 | head -20", timeout=5)

# Check config for migrations path
run(c, "grep -i migrat /etc/aggrelay/config.yaml 2>&1; grep -i migrat /tmp/Aggrelay/configs/aggrelay-api.yaml.example 2>&1", timeout=5)

# Try running from source directory
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /tmp/Aggrelay && /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml 2>&1", timeout=120)

# Also check source cmd/migrate/main.go for flags
run(c, "cat /tmp/Aggrelay/cmd/aggrelay-migrate/main.go 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
