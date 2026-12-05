import paramiko, sys, time, base64

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}")
    return ec

def write_file(c, path, content):
    b64 = base64.b64encode(content.encode()).decode()
    run(c, f"echo '{b64}' | base64 -d > {path}", timeout=10)

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Fix Redis config directory issue
run(c, "mkdir -p /etc/redis && ls -la /etc/redis/")
redis_conf = """bind 127.0.0.1
port 6379
protected-mode yes
daemonize no
supervised systemd
pidfile /run/redis/redis.pid
logfile /var/log/redis/redis.log
dir /var/lib/redis
maxmemory 128mb
maxmemory-policy allkeys-lru
maxclients 64
maxmemory-clients 10%
save ""
appendonly no
aclfile /etc/redis/aggrelay-users.acl
"""
write_file(c, "/etc/redis/redis.conf", redis_conf)
acl = """user default off
user aggrelay on >REPLACE_WITH_REDIS_PASSWORD ~aggrelay:* +@all
"""
write_file(c, "/etc/redis/aggrelay-users.acl", acl)
run(c, "chown redis:redis /etc/redis/redis.conf /etc/redis/aggrelay-users.acl && chmod 0600 /etc/redis/redis.conf /etc/redis/aggrelay-users.acl", timeout=10)
run(c, "systemctl restart redis.service && sleep 2 && systemctl is-active redis.service && redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING", timeout=30)
run(c, "redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning CONFIG GET bind 2>&1; redis-cli CONFIG GET aclfile 2>&1", timeout=10)

# 2. Debug PgBouncer
run(c, "journalctl -u pgbouncer.service --no-pager -n 30 2>&1", timeout=10)
run(c, "cat /etc/pgbouncer/pgbouncer.ini 2>&1", timeout=10)
run(c, "cat /etc/pgbouncer/userlist.txt 2>&1", timeout=10)

c.close()
print("\n=== DONE ===")
