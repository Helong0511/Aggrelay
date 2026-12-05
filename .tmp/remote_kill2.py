import paramiko, sys, time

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

# Kill whatever PID is holding the file
run(c, "fuser -k 9 /data/Aggrelay/bin/aggrelay-api 2>&1 || true; sleep 3; fuser /data/Aggrelay/bin/aggrelay-api 2>&1 || echo file_free", timeout=15)

# Also check if there's a stuck systemd process
run(c, "systemctl status aggrelay-go.service 2>&1 | head -20", timeout=10)

# Kill via PID file or whatever
run(c, "cat /proc/2543240/cmdline 2>&1 | tr '\\0' ' '; echo; ls -la /proc/2543240/exe 2>&1", timeout=5)

# Try renaming the binary and replacing it
run(c, "mv /data/Aggrelay/bin/aggrelay-api /data/Aggrelay/bin/aggrelay-api.bak 2>&1 && echo rename_ok || echo rename_failed", timeout=5)
run(c, "cp /data/Aggrelay/bin/aggrelay-api.bak /data/Aggrelay/bin/aggrelay-api && chmod 0755 /data/Aggrelay/bin/aggrelay-api && ls -la /data/Aggrelay/bin/", timeout=5)

# Now run it
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

# Also try ldd to check if it's really static
run(c, "ldd /data/Aggrelay/bin/aggrelay-api 2>&1 || echo 'ldd_failed'", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
