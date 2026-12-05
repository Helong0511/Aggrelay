import paramiko, sys, time

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=45):
    print(f"\n>>> {cmd[:140]}")
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}")
    return ec

def write_file(c, path, content):
    """Write file via shell heredoc (more reliable than SFTP for new files)."""
    # Escape single quotes for heredoc
    safe = content.replace("'", "'\\''")
    _, so, se = c.exec_command(f"cat > {path} << 'PYEOF'\n{content}\nPYEOF", timeout=15)
    # Actually use base64 to avoid escaping issues
    import base64
    b64 = base64.b64encode(content.encode()).decode()
    _, so, se = c.exec_command(f"echo '{b64}' | base64 -d > {path}", timeout=15)
    err = se.read().decode(errors="replace").strip()
    if err: print(f"  [write err] {err}")

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# ===== REDIS 6.2 =====
run(c, "touch /etc/redis/redis.conf /etc/redis/aggrelay-users.acl && chown redis:redis /etc/redis/redis.conf /etc/redis/aggrelay-users.acl && chmod 0600 /etc/redis/redis.conf /etc/redis/aggrelay-users.acl", timeout=10)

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

run(c, "systemctl enable redis.service && systemctl restart redis.service", timeout=30)
time.sleep(3)
run(c, "systemctl is-active redis.service; redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING 2>&1", timeout=10)

# ===== PGBOUNCER =====
run(c, "mkdir -p /etc/pgbouncer && touch /etc/pgbouncer/pgbouncer.ini /etc/pgbouncer/userlist.txt && chown postgres:postgres /etc/pgbouncer/pgbouncer.ini /etc/pgbouncer/userlist.txt && chmod 0600 /etc/pgbouncer/pgbouncer.ini /etc/pgbouncer/userlist.txt", timeout=10)

pgb_ini = """[databases]
aggrelay = host=127.0.0.1 port=5432 dbname=aggrelay user=aggrelay

[pgbouncer]
pool_mode = transaction
listen_addr = 127.0.0.1
listen_port = 6432
auth_type = scram-sha-256
auth_file = /etc/pgbouncer/userlist.txt
logfile = /var/log/pgbouncer/pgbouncer.log
pidfile = /run/pgbouncer/pgbouncer.pid
admin_users = postgres
stats_users = postgres
max_client_conn = 200
default_pool_size = 5
max_db_connections = 10
max_user_connections = 10
reserve_pool_size = 2
reserve_pool_timeout = 3
query_wait_timeout = 10
idle_transaction_timeout = 30
server_idle_timeout = 300
server_lifetime = 1800
client_idle_timeout = 3600
server_connect_timeout = 5
server_login_retry = 1
max_prepared_statements = 0
"""
write_file(c, "/etc/pgbouncer/pgbouncer.ini", pgb_ini)

# Get SCRAM verifier from PostgreSQL
run(c, "sudo -u postgres /usr/pgsql-16/bin/psql -t -A -c \"SELECT rolname || ' ' || rolpassword FROM pg_authid WHERE rolname = 'aggrelay';\" > /etc/pgbouncer/userlist.txt && chown postgres:postgres /etc/pgbouncer/userlist.txt && chmod 0600 /etc/pgbouncer/userlist.txt && cat /etc/pgbouncer/userlist.txt", timeout=10)

# Start PgBouncer
run(c, "systemctl enable pgbouncer.service && systemctl restart pgbouncer.service 2>&1", timeout=15)
time.sleep(3)
run(c, "systemctl is-active pgbouncer.service; ss -tlnp | grep 6432", timeout=10)
run(c, "psql -h 127.0.0.1 -p 6432 -U aggrelay -d aggrelay -c 'SELECT 1;' -W <<< 'REPLACE_WITH_PROD_PASSWORD' 2>&1", timeout=15)

c.close()
print("\n=== DONE ===")
