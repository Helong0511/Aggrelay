import paramiko, sys, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
PG = "sudo -u postgres /usr/pgsql-16/bin/psql"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Each ALTER SYSTEM individually with proper quoting
params = [
    "listen_addresses = '127.0.0.1'",
    "max_connections = 20",
    "reserved_connections = 3",
    "shared_buffers = '128MB'",
    "effective_cache_size = '768MB'",
    "work_mem = '2MB'",
    "maintenance_work_mem = '64MB'",
    "max_worker_processes = 2",
    "max_parallel_workers = 1",
    "max_parallel_workers_per_gather = 1",
    "password_encryption = 'scram-sha-256'",
    "log_timezone = 'UTC'",
    "statement_timeout = '30s'",
    "lock_timeout = '5s'",
    "idle_in_transaction_session_timeout = '30s'",
]
for p in params:
    run(c, f'{PG} -c "ALTER SYSTEM SET {p};"', timeout=15)

# Restart and verify
run(c, "systemctl restart postgresql-16.service", timeout=30); time.sleep(3)
run(c, f"/usr/pgsql-16/bin/pg_isready -h 127.0.0.1 -p 5432", timeout=10)
run(c, f'{PG} -c "SELECT name, setting FROM pg_settings WHERE name IN (\'max_connections\', \'shared_buffers\', \'listen_addresses\', \'max_worker_processes\', \'effective_cache_size\');"', timeout=15)

# Create user + DB (separate commands, no transaction)
run(c, f'{PG} -c "DROP DATABASE IF EXISTS aggrelay;"', timeout=15)
run(c, f'{PG} -c "DROP USER IF EXISTS aggrelay;"', timeout=15)
run(c, f'{PG} -c "CREATE USER aggrelay WITH PASSWORD \'REPLACE_WITH_PROD_PASSWORD\';"', timeout=15)
run(c, f'{PG} -c "CREATE DATABASE aggrelay OWNER aggrelay ENCODING \'UTF8\' LC_COLLATE=\'C\' LC_CTYPE=\'C\' TEMPLATE=template0;"', timeout=15)
run(c, f'{PG} -d aggrelay -c "ALTER SCHEMA public OWNER TO aggrelay; GRANT ALL ON SCHEMA public TO aggrelay;"', timeout=15)

# Verify connection
run(c, "/usr/pgsql-16/bin/psql -U aggrelay -h 127.0.0.1 -d aggrelay -c 'SELECT current_user, current_database();' -W <<< 'REPLACE_WITH_PROD_PASSWORD'", timeout=15)

c.close()
print("\n=== DONE ===")
