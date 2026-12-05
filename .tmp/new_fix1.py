import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-600:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Redis failure reason
run(c, "sudo journalctl -u redis-server --no-pager -n 15 2>&1 | tail -15", timeout=30)

# Fix PG role password using env file (root can read it)
run(c, """sudo bash -c '
set -a; source /etc/aggrelay/aggrelay.env; set +a
sudo -u postgres /usr/lib/postgresql/16/bin/psql -c "ALTER ROLE aggrelay_api LOGIN PASSWORD '"'"'$(cat /etc/aggrelay/aggrelay.env | grep AGGRELAY_DB_PASSWORD | cut -d= -f2)'"'"';"
' 2>&1 || sudo -u postgres /usr/lib/postgresql/16/bin/psql -tAc "SELECT 1" """, timeout=30)

# simpler robust approach
run(c, """sudo bash -c 'PW=$(grep AGGRELAY_DB_PASSWORD /etc/aggrelay/aggrelay.env | cut -d= -f2)
su - postgres -c "/usr/lib/postgresql/16/bin/psql -c \\"ALTER ROLE aggrelay_api LOGIN PASSWORD '"'"'$PW'"'"';\\""
echo pw_fixed'""", timeout=30)

# verify pg
run(c, """sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a
PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -tAc "SELECT '"'"'pg_ok'"'"';"'""", timeout=30)

c.close()
print("\n=== FIX1 DONE ===", flush=True)
