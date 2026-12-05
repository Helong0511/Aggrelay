import paramiko, sys, time
HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=180):
    print(f"\n>>> {cmd[:120]}{'...' if len(cmd)>120 else ''}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    exit_code = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={exit_code}")
    return exit_code, out, err

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Step 1: PGDG repo for RHEL 8 compatibility
run(c, "dnf install -y https://download.postgresql.org/pub/repos/yum/reporpms/EL-8-x86_64/pgdg-redhat-repo-latest.noarch.rpm", timeout=120)
run(c, "dnf module disable postgresql -y", timeout=60)

# Step 2: Install PostgreSQL 16 + contrib
run(c, "dnf install -y postgresql16-server postgresql16-contrib postgresql16-libs postgresql16 postgresql16-devel postgresql16-setup", timeout=180)

# Step 3: Install PgBouncer, Redis, Nginx
run(c, "dnf install -y pgbouncer redis nginx", timeout=120)

# Step 4: Verify installed versions
run(c, "postgres --version; pg_config --version; pgbouncer --version 2>&1 | head -1; redis-server --version; nginx -v 2>&1")

c.close()
print("\n=== DONE ===")
