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

# Step 1: Stop systemd service first
run(c, "systemctl stop aggrelay-go.service 2>&1; pkill -f aggrelay-api 2>/dev/null; sleep 2; ps aux | grep aggrelay | grep -v grep", timeout=15)

# Step 2: Manual run as root with env
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo manual_exit=$?", timeout=15)

# Step 3: Manual run as aggrelay
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 sudo -E -u aggrelay /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo aggrelay_exit=$?", timeout=15)

# Step 4: Check bin dir perms
run(c, "ls -ld /data /data/Aggrelay /data/Aggrelay/bin", timeout=5)

# Step 5: Check if there are extended attributes or SELinux
run(c, "getfattr -d /data/Aggrelay/bin/aggrelay-api 2>&1 || echo no_xattr; getenforce 2>&1", timeout=5)

c.close()
print("\n=== DONE ===", flush=True)
