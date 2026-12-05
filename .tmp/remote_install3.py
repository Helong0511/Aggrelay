import paramiko, sys, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"
LOG = "/tmp/aggrelay_install.log"

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

def run_bg(c, cmd, label, expect_sec=300):
    """Run command in background, poll for completion."""
    bg_cmd = f"nohup bash -c '{cmd}' > {LOG} 2>&1 & echo $!"
    _, so, _ = c.exec_command(bg_cmd)
    pid = so.read().decode().strip()
    print(f"\n[{label}] started pid={pid}, waiting up to {expect_sec}s...")

    for i in range(0, expect_sec, 15):
        time.sleep(15)
        _, so, _ = c.exec_command(f"kill -0 {pid} 2>/dev/null && echo RUNNING || echo DONE")
        status = so.read().decode().strip()
        if status == "DONE":
            break
        if i % 60 == 0 and i > 0:
            _, so, _ = c.exec_command(f"tail -5 {LOG}")
            print(f"  ... at {i}s: {so.read().decode().strip()}")

    _, so, _ = c.exec_command(f"tail -30 {LOG}; echo '---EXIT_CODE---'; cat {LOG} | tail -1 | grep -oP 'exit=\\d+' || echo ''; rm -f {LOG}")
    print(so.read().decode(errors="replace")[-3000:])

# Install PostgreSQL 16
run_bg(c, "dnf install -y --nogpgcheck postgresql16-server postgresql16-contrib postgresql16-libs postgresql16; echo \"exit=$?\"", "PG16", expect_sec=480)

# Install PgBouncer, Redis, Nginx
run_bg(c, "dnf install -y pgbouncer redis nginx; echo \"exit=$?\"", "OTHERS", expect_sec=300)

# Verify versions
run_bg(c, "postgres --version; pg_config --version; pgbouncer --version 2>&1 | head -1; redis-server --version; nginx -v 2>&1; echo '---UNITS---'; rpm -ql postgresql16-server | grep service; echo '---PGUNIT---'; systemctl list-unit-files 'postgresql*' --no-pager 2>/dev/null | head -10; echo '---RESETPG---'; postgresql-16-setup initdb 2>&1 | tail -5; echo \"initdb_exit=$?\"", "VERIFY_INITDB", expect_sec=60)

c.close()
print("\n=== ALL DONE ===")
