import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:160]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Stop systemd restart storm
run(c, "systemctl stop aggrelay-go.service && systemctl disable aggrelay-go.service", timeout=10)

# Check aggrelay.env can be sourced by aggrelay user
run(c, "sudo -u aggrelay bash -c 'source /etc/aggrelay/aggrelay.env && echo DB=$AGGRELAY_DB_PASSWORD && echo REDIS=$AGGRELAY_REDIS_PASSWORD'", timeout=10)

# Manual run as aggrelay user
run(c, "sudo -u aggrelay bash -c 'source /etc/aggrelay/aggrelay.env && cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml' 2>&1; echo exit=$?", timeout=15)

# Also try without aggrelay user (as root) through EnvironmentFile
run(c, "bash -c 'set -a && source /etc/aggrelay/aggrelay.env && set +a && cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml' 2>&1; echo exit=$?", timeout=15)

# Check systemd issue - maybe ProtectSystem=full blocks /data?
run(c, "sudo -u aggrelay bash -c 'ls -la /data/Aggrelay/bin/aggrelay-api && /data/Aggrelay/bin/aggrelay-api -h 2>&1' 2>&1", timeout=10)

# Check log dir writable
run(c, "sudo -u aggrelay bash -c 'touch /var/log/aggrelay/test && echo writable && rm /var/log/aggrelay/test'", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
