import paramiko, sys
HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

# Install PostgreSQL 16
run(c, "dnf install -y --nogpgcheck postgresql16-server postgresql16-contrib postgresql16-libs postgresql16", timeout=300)

# Install PgBouncer, Redis, Nginx
run(c, "dnf install -y pgbouncer redis nginx", timeout=180)

# Verify versions
run(c, "postgres --version; pg_config --version; pgbouncer --version 2>&1 | head -1; redis-server --version; nginx -v 2>&1")

# Show installed unit names and paths
run(c, "rpm -ql postgresql16-server | grep -E '\\.(service|setup)$|/initdb|/contrib/' | head -10; echo '---'; systemctl list-unit-files 'postgresql*' 'pgbouncer*' 'redis*' 'nginx*' --no-pager 2>/dev/null | head -10")

c.close()
print("\n=== DONE ===")
