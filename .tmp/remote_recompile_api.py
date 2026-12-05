import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=120):
    print(f"\n>>> {cmd[:160]}")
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

# Restore Redis ACL first
run(c, "cat /etc/redis/aggrelay-users.acl.bak > /etc/redis/aggrelay-users.acl && cat /etc/redis/aggrelay-users.acl && systemctl restart redis.service && sleep 2 && redis-cli -u redis://aggrelay:REPLACE_WITH_REDIS_PASSWORD@127.0.0.1:6379 PING", timeout=15)

# Recompile aggrelay-api on server (use GOGC=30 to reduce memory pressure)
run(c, "cd /tmp/Aggrelay && GOGC=30 GOMAXPROCS=1 CGO_ENABLED=0 go build -o /data/Aggrelay/bin/aggrelay-api -ldflags='-s -w' ./cmd/aggrelay-api 2>&1", timeout=600)

# Verify and run
run(c, "ls -lh /data/Aggrelay/bin/aggrelay-api && file /data/Aggrelay/bin/aggrelay-api", timeout=5)
run(c, "export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; cd /data/Aggrelay && timeout 5 /data/Aggrelay/bin/aggrelay-api -config /etc/aggrelay/config.yaml 2>&1; echo exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
