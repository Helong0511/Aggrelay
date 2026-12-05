import paramiko, sys, os, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:120]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-200:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Quick status check of all services
for svc in ["postgresql-16", "redis", "pgbouncer", "nginx"]:
    run(c, f"systemctl is-active {svc}.service 2>&1; ss -tlnp | grep -E '5432|6379|6432|8080' | head -5")

# Check binaries already on server
run(c, "ls -lh /data/Aggrelay/bin/aggrelay-* 2>&1", timeout=10)
run(c, "which go; go version 2>&1 || echo no_go", timeout=5)

# Check if we can compile on server directly
run(c, "sudo -u postgres /usr/pgsql-16/bin/psql -t -A -c 'SELECT 1;' 2>&1", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
