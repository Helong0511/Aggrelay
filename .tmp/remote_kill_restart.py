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

# Step 1: Force stop and disable
run(c, "systemctl disable aggrelay-go.service && systemctl stop aggrelay-go.service 2>&1; echo disable_exit=$?", timeout=15)
time.sleep(2)

# Step 2: Kill any remaining processes
run(c, "pkill -9 -f aggrelay-api 2>/dev/null; killall -9 aggrelay-api 2>/dev/null; sleep 2; ps aux | grep aggrelay-api | grep -v grep || echo 'no_process'", timeout=10)

# Step 3: Wait for file to be released
run(c, "for i in $(seq 1 10); do if ! fuser /data/Aggrelay/bin/aggrelay-api 2>/dev/null; then echo 'file_free'; break; fi; sleep 1; done", timeout=15)

# Step 4: Run manually as root
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 8 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo manual_exit=$?", timeout=20)

c.close()
print("\n=== DONE ===", flush=True)
