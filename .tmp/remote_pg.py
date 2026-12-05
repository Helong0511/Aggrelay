import paramiko, sys, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
PG_BIN = "/usr/pgsql-16/bin"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:120]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec, out, err

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Enable and start PostgreSQL
run(c, "systemctl enable postgresql-16.service", timeout=30)
run(c, "systemctl start postgresql-16.service", timeout=30)
time.sleep(2)
run(c, "systemctl is-active postgresql-16.service", timeout=30)
run(c, f"{PG_BIN}/pg_isready -h 127.0.0.1 -p 5432", timeout=30)

# 2. ALTER SYSTEM set all tuning params
alter_sqls = [
    "ALTER SYSTEM SET listen_addresses = '127.0.0.1';",
    "ALTER SYSTEM SET max_connections = 20;",
    "ALTER SYSTEM SET reserved_connections = 3;",
    "ALTER SYSTEM SET shared_buffers = 128MB;",
    "ALTER SYSTEM SET effective_cache_size = 768MB;",
    "ALTER SYSTEM SET work_mem = '2MB';",
    "ALTER SYSTEM SET maintenance_work_mem = '64MB';",
    "ALTER SYSTEM SET max_worker_processes = 2;",
    "ALTER SYSTEM SET max_parallel_workers = 1;",
    "ALTER SYSTEM SET max_parallel_workers_per_gather = 1;",
    "ALTER SYSTEM SET password_encryption = 'scram-sha-256';",
    "ALTER SYSTEM SET log_timezone = 'UTC';",
    "ALTER SYSTEM SET statement_timeout = '30s';",
    "ALTER SYSTEM SET lock_timeout = '5s';",
    "ALTER SYSTEM SET idle_in_transaction_session_timeout = '30s';",
]
alter_cmd = f"{PG_BIN}/psql -U postgres -t -c \"" + " ".join(alter_sqls) + "\""
run(c, alter_cmd, timeout=30)

# 3. Restart to apply changes
run(c, "systemctl restart postgresql-16.service", timeout=30)
time.sleep(2)
run(c, "systemctl is-active postgresql-16.service", timeout=30)

# 4. Verify applied config
run(c, f"{PG_BIN}/psql -U postgres -c \"SHOW max_connections; SHOW shared_buffers; SHOW effective_cache_size; SHOW max_worker_processes; SHOW listen_addresses;\"", timeout=30)

# 5. Create aggrelay user and database
run(c, f"{PG_BIN}/psql -U postgres -c \"DROP DATABASE IF EXISTS aggrelay; DROP USER IF EXISTS aggrelay; CREATE USER aggrelay WITH PASSWORD 'REPLACE_WITH_PROD_PASSWORD'; CREATE DATABASE aggrelay OWNER aggrelay ENCODING 'UTF8' LC_COLLATE='C' LC_CTYPE='C' TEMPLATE=template0; GRANT ALL PRIVILEGES ON DATABASE aggrelay TO aggrelay;\"", timeout=30)
run(c, f"{PG_BIN}/psql -U postgres -d aggrelay -c \"ALTER SCHEMA public OWNER TO aggrelay; GRANT ALL ON SCHEMA public TO aggrelay;\"", timeout=30)
run(c, f"{PG_BIN}/psql -U aggrelay -d aggrelay -h 127.0.0.1 -c \"SELECT current_user, current_database();\"", timeout=30)

c.close()
print("\n=== DONE ===")
