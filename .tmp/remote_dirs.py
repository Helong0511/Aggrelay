import paramiko, sys, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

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

# aggrelay user (system account)
run(c, "getent passwd aggrelay || useradd --system --no-create-home --shell /usr/sbin/nologin aggrelay", timeout=30)

# /data/Aggrelay directory structure
run(c, "mkdir -p /data/Aggrelay/bin /data/Aggrelay/files /data/Aggrelay/backups && chown aggrelay:aggrelay /data/Aggrelay /data/Aggrelay/files /data/Aggrelay/backups && chmod 0750 /data/Aggrelay && chmod 0750 /data/Aggrelay/files && chmod 0750 /data/Aggrelay/backups", timeout=30)
run(c, "chown root:root /data/Aggrelay/bin && chmod 0755 /data/Aggrelay/bin", timeout=30)

# /etc/aggrelay config dir
run(c, "mkdir -p /etc/aggrelay && chown root:root /etc/aggrelay && chmod 0750 /etc/aggrelay", timeout=30)

# /var/log/aggrelay log dir
run(c, "mkdir -p /var/log/aggrelay && chown aggrelay:aggrelay /var/log/aggrelay && chmod 0750 /var/log/aggrelay", timeout=30)

# PostgreSQL paths for reference
run(c, "echo '=== PG paths ==='; ls /var/lib/pgsql/16/data/ | head -20; echo '---'; ls /usr/pgsql-16/bin/ | head -10; echo '---'; systemctl list-unit-files 'postgresql*' 'pgbouncer*' 'redis*' 'nginx*' --no-pager 2>/dev/null")

# Check pg_hba.conf current content
run(c, "echo '=== pg_hba.conf ==='; cat /var/lib/pgsql/16/data/pg_hba.conf | grep -v '^#' | grep -v '^$'", timeout=30)
run(c, "echo '=== listen in postgresql.conf ==='; grep -E 'listen_addresses|port' /var/lib/pgsql/16/data/postgresql.conf | grep -v '^#'", timeout=30)

# Create database user aggrelay in advance (no password yet)
run(c, "/usr/pgsql-16/bin/psql -U postgres -c \"SELECT usename FROM pg_user;\" 2>&1 | head -10", timeout=30)

c.close()
print("\n=== DONE ===")
