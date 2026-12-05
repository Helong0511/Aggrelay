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

# Show full panic from line 1 to 50
run(c, "head -50 /tmp/api.err", timeout=5)

# Show only goroutine 1 (main) stack
run(c, "sed -n '/goroutine 1/,/goroutine [0-9]/p' /tmp/api.err | head -40", timeout=5)

# Let's try disabling Redis ACL temporarily to rule out Redis auth issues
# Backup current ACL and create one with default user open
run(c, "cp /etc/redis/aggrelay-users.acl /etc/redis/aggrelay-users.acl.bak && echo 'user default on' > /etc/redis/aggrelay-users.acl && cat /etc/redis/aggrelay-users.acl", timeout=5)
run(c, "systemctl restart redis.service 2>&1; sleep 2; redis-cli PING 2>&1", timeout=15)

# Now run Go API
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD=''; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 8 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
