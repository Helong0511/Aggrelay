import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=60):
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

# Step 1: Verify binaries are executable
run(c, "ls -la /data/Aggrelay/bin/aggrelay-* && file /data/Aggrelay/bin/aggrelay-api", timeout=5)

# Step 2: Quick PG connectivity
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c 'SELECT version();' 2>&1", timeout=10)

# Step 3: Database migration (dry-run first)
run(c, "export DATABASE_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export JWT_SIGNING_KEY='temp_key_that_is_at_least_32_chars_long_enough'; export WEBHOOK_INBOX_SECRET='temp_webhook_secret_enough_chars'; /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml -dry-run 2>&1", timeout=60)

# Step 4: Actual migration
run(c, "export DATABASE_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export JWT_SIGNING_KEY='temp_key_that_is_at_least_32_chars_long_enough'; export WEBHOOK_INBOX_SECRET='temp_webhook_secret_enough_chars'; /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml 2>&1", timeout=120)

# Step 5: Verify tables created
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c '\\dt' 2>&1", timeout=10)

c.close()
print("\n=== MIGRATION DONE ===", flush=True)
