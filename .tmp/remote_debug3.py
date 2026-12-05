import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:200]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-3000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Stop restart storm
run(c, "systemctl stop aggrelay-go.service && systemctl reset-failed aggrelay-go.service", timeout=10)

# Check current unit file
run(c, "cat /etc/systemd/system/aggrelay-go.service", timeout=5)

# Get the actual error from journalctl - with -x and -o verbose
run(c, "journalctl -u aggrelay-go.service --no-pager -o verbose -n 30 2>&1", timeout=10)

# Also try running the ExecStart directly as aggrelay user to see exact error
run(c, "sudo -u aggrelay bash -c 'source /etc/aggrelay/aggrelay.env && cd /data/Aggrelay && /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml' 2>&1 & PID=$!; sleep 3; kill $PID 2>/dev/null; wait $PID 2>/dev/null", timeout=15)

# Check if the binary path and config path are fully accessible
run(c, "sudo -u aggrelay bash -c 'ls -la /data/Aggrelay/bin/aggrelay-api /etc/aggrelay/config.yaml /etc/aggrelay/aggrelay.env && echo ALL_ACCESSIBLE'", timeout=5)

# Check ProtectSystem issue - run with strace via systemd
run(c, "systemd-run -u aggrelay -E AGGRELAY_DB_PASSWORD=REPLACE_WITH_PROD_PASSWORD -E AGGRELAY_REDIS_PASSWORD=REPLACE_WITH_REDIS_PASSWORD -E AGGRELAY_JWT_SECRET=tempkey_32chars_long_enough_xxxxx -E AGGRELAY_WEBHOOK_SECRET=temp_webhook_secret_enough -p WorkingDirectory=/data/Aggrelay -p EnvironmentFile=/etc/aggrelay/aggrelay.env -t /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1 | head -20", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
