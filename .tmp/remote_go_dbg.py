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

# Check what init functions exist in aggrelay-api unique packages
run(c, "cd /tmp/Aggrelay && go list -f '{{.ImportPath}} {{.Dir}}' -deps ./cmd/aggrelay-api | grep -E 'aggrelay|go-zero|go-redis' | head -20", timeout=30)

# Compare with migrate
run(c, "cd /tmp/Aggrelay && go list -f '{{.ImportPath}}' -deps ./cmd/aggrelay-api | sort > /tmp/api_deps.txt && go list -f '{{.ImportPath}}' -deps ./cmd/aggrelay-migrate | sort > /tmp/migrate_deps.txt && diff /tmp/api_deps.txt /tmp/migrate_deps.txt | head -40", timeout=30)

# Also check: strace aggrelay-api to see what happens before panic
run(c, "which strace 2>&1 || echo no_strace", timeout=5)
run(c, "cd /data/Aggrelay && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; timeout 3 bash -x /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1 | head -10; echo exit=$?", timeout=10)

# Try with GODEBUG settings
run(c, "cd /data/Aggrelay && export GODEBUG=asyncpreemptoff=1; export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

# Try with GOGC=off
run(c, "cd /data/Aggrelay && export GOGC=off; export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
