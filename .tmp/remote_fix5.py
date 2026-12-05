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

# ===== REDIS 6.2: remove maxmemory-clients (7.0+) =====
run(c, "cp /etc/redis.conf.bak /etc/redis.conf && chown redis:redis /etc/redis.conf && chmod 0640 /etc/redis.conf")
redis_overrides = """
# === Aggrelay Production Overrides ===
maxmemory 128mb
maxmemory-policy allkeys-lru
maxclients 64
save ""
appendonly no
aclfile /etc/redis/aggrelay-users.acl
"""
b64 = base64.b64encode(redis_overrides.encode()).decode()
run(c, f"echo '{b64}' | base64 -d >> /etc/redis.conf")
run(c, "chown redis:redis /etc/redis.conf && chmod 0640 /etc/redis.conf")

acl = "user default off\nuser aggrelay on >REPLACE_WITH_REDIS_PASSWORD ~aggrelay:* +@all\n"
b64 = base64.b64encode(acl.encode()).decode()
run(c, f"echo '{b64}' | base64 -d > /etc/redis/aggrelay-users.acl && chown redis:redis /etc/redis/aggrelay-users.acl && chmod 0600 /etc/redis/aggrelay-users.acl")

run(c, "systemctl restart redis.service && sleep 2 && systemctl is-active redis.service", timeout=20)
run(c, "redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING; redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning CONFIG GET maxmemory", timeout=10)

# ===== PGBOUNCER: fix log dir =====
run(c, "ls -la /var/log/pgbouncer/ 2>&1; ls -la /run/pgbouncer/ 2>&1")
run(c, "mkdir -p /var/log/pgbouncer && chown pgbouncer:pgbouncer /var/log/pgbouncer && chmod 0750 /var/log/pgbouncer", timeout=10)
run(c, "touch /var/log/pgbouncer/pgbouncer.log && chown pgbouncer:pgbouncer /var/log/pgbouncer/pgbouncer.log && chmod 0600 /var/log/pgbouncer/pgbouncer.log", timeout=10)
run(c, "systemctl restart pgbouncer.service 2>&1; sleep 2; systemctl is-active pgbouncer.service 2>&1", timeout=15)
run(c, "journalctl -u pgbouncer.service --no-pager -n 10 2>&1; ss -tlnp | grep 6432", timeout=10)

# Test PgBouncer connection with correct userlist
run(c, '''PGPASSWORD='REPLACE_WITH_PROD_PASSWORD' psql -h 127.0.0.1 -p 6432 -U aggrelay -d aggrelay -c 'SELECT 1 as pgbouncer_ok;' 2>&1''', timeout=15)

c.close()
print("\n=== DONE ===")
