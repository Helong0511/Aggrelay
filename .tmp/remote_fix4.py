import paramiko, sys, base64, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}")
    return ec

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# ===== REDIS: restore backup, view error =====
run(c, "journalctl -u redis.service --no-pager -n 20 2>&1", timeout=10)
run(c, "cp /etc/redis.conf.bak /etc/redis.conf && chown redis:redis /etc/redis.conf && chmod 0640 /etc/redis.conf && systemctl restart redis.service && sleep 2 && systemctl is-active redis.service", timeout=20)
run(c, "redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING", timeout=10)

# Now safely append Aggrelay overrides at end
run(c, "cat >> /etc/redis.conf << 'RDEOF'\n\n# === Aggrelay Production Overrides ===\nmaxmemory 128mb\nmaxmemory-policy allkeys-lru\nmaxclients 64\nmaxmemory-clients 10%\nsave \"\"\nappendonly no\naclfile /etc/redis/aggrelay-users.acl\nRDEOF")
run(c, "chown redis:redis /etc/redis.conf && chmod 0640 /etc/redis.conf")

# Create ACL file  
acl = "user default off\nuser aggrelay on >REPLACE_WITH_REDIS_PASSWORD ~aggrelay:* +@all\n"
b64 = base64.b64encode(acl.encode()).decode()
run(c, f"echo '{b64}' | base64 -d > /etc/redis/aggrelay-users.acl && chown redis:redis /etc/redis/aggrelay-users.acl && chmod 0600 /etc/redis/aggrelay-users.acl && cat /etc/redis/aggrelay-users.acl", timeout=10)

run(c, "systemctl restart redis.service && sleep 2 && systemctl is-active redis.service", timeout=20)
run(c, "redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning CONFIG GET aclfile; redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning CONFIG GET maxmemory", timeout=10)

# ===== PGBOUNCER: fix ownership + test =====
run(c, "chown -R pgbouncer:pgbouncer /etc/pgbouncer/ && chmod 0600 /etc/pgbouncer/pgbouncer.ini /etc/pgbouncer/userlist.txt && ls -la /etc/pgbouncer/", timeout=10)
run(c, "systemctl restart pgbouncer.service 2>&1; sleep 2; systemctl is-active pgbouncer.service 2>&1", timeout=15)
run(c, "journalctl -u pgbouncer.service --no-pager -n 10 2>&1; ss -tlnp | grep 6432", timeout=10)

c.close()
print("\n=== DONE ===")
