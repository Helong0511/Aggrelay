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

# Check binary permissions and format
run(c, "ls -la /data/Aggrelay/bin/aggrelay-api && file /data/Aggrelay/bin/aggrelay-api", timeout=5)
run(c, "readelf -l /data/Aggrelay/bin/aggrelay-api | head -10 2>&1 || echo not_elf", timeout=5)

# Check dir perms
run(c, "ls -la /var/log/aggrelay/ 2>&1; ls -la /data/Aggrelay/ 2>&1", timeout=5)

# Fix log dir permissions (aggrelay user needs to write)
run(c, "chown -R aggrelay:aggrelay /var/log/aggrelay /data/Aggrelay/files /data/Aggrelay/backups 2>&1", timeout=5)
run(c, "ls -la /var/log/aggrelay/ /data/Aggrelay/files 2>&1", timeout=5)

# Try running manually as aggrelay user
run(c, "sudo -u aggrelay /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1 &\nPID=$!\nsleep 3\nkill $PID 2>/dev/null\nwait $PID 2>/dev/null", timeout=15)

# Also try running as root to see if it works
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1 &\nPID=$!\nsleep 3\nkill $PID 2>/dev/null\nwait $PID 2>/dev/null", timeout=15)

# Logs
run(c, "journalctl -u aggrelay-go.service --no-pager -n 20 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
