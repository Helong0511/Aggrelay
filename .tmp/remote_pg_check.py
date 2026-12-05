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

# Check PostgreSQL: aggrelay user exists? password set?
run(c, "sudo -u postgres /usr/pgsql-16/bin/psql -c \"SELECT rolname, rolcanlogin FROM pg_authid WHERE rolname='aggrelay';\" 2>&1", timeout=10)
run(c, "sudo -u postgres /usr/pgsql-16/bin/psql -c \"SELECT datname, datdba FROM pg_database WHERE datname='aggrelay';\" 2>&1", timeout=10)

# Try connecting with placeholder password (from aggrelay.env)
run(c, "PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c 'SELECT 1 as test;' 2>&1", timeout=10)

# Also try trust/local
run(c, "sudo -u aggrelay /usr/pgsql-16/bin/psql -h 127.0.0.1 -U aggrelay -d aggrelay -c 'SELECT 1 as test_local;' 2>&1", timeout=10)

# Check pg_hba.conf
run(c, "grep -v '^#' /var/lib/pgsql/16/data/pg_hba.conf | grep -v '^$' 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
