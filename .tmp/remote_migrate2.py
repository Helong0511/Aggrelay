import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=120):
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

# Run migration (source env vars from aggrelay.env)
run(c, "source /etc/aggrelay/aggrelay.env && /data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml 2>&1", timeout=120)

# Verify tables
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c '\\dt' 2>&1", timeout=10)

# Check table counts
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c \"SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename;\" 2>&1", timeout=10)

c.close()
print("\n=== MIGRATION DONE ===", flush=True)
