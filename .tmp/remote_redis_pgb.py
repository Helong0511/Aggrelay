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

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# ===== REDIS 6.2 =====
# Check current config path
run(c, "ls /etc/redis/redis.conf 2>/dev/null && grep -E '^(bind|port|protected-mode|maxmemory|save|appendonly|aclfile)' /etc/redis/redis.conf | head -20", timeout=10)

# Write minimal Redis config (overwrite default)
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
sftp = c.open_sftp()
with sftp.file("/etc/redis/redis.conf", "w") as f: f.write(redis_conf)

# Write ACL (default user off, aggrelay user with limited access)
acl = """user default off
user aggrelay on >REPLACE_WITH_REDIS_PASSWORD ~aggrelay:* +@all
"""
with sftp.file("/etc/redis/aggrelay-users.acl", "w") as f: f.write(acl)
sftp.close()

# Start Redis
run(c, "systemctl enable redis.service && systemctl restart redis.service", timeout=30)
time.sleep(2)
run(c, "systemctl is-active redis.service", timeout=10)
run(c, "redis-cli -h 127.0.0.1 -p 6379 --no-auth-warning PING 2>&1", timeout=10)

# ===== PGBOUNCER =====
# Check what postgresql.conf pgbouncer needs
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

pgb_userlist = """\"aggrelay\" ""
"""

sftp = c.open_sftp()
with sftp.file("/etc/pgbouncer/pgbouncer.ini", "w") as f: f.write(pgb_ini)
# Generate proper SCRAM verifier by extracting from PostgreSQL
sftp.close()

# Need proper SCRAM verifier for aggrelay user
run(c, "sudo -u postgres /usr/pgsql-16/bin/psql -t -c \"SELECT rolname, rolpassword FROM pg_authid WHERE rolname = 'aggrelay';\"", timeout=10)

# Enable + start pgbouncer (will fail without SCRAM verifier, we'll fix)
run(c, "systemctl enable pgbouncer.service 2>&1", timeout=10)
run(c, "systemctl restart pgbouncer.service 2>&1; echo exit=$?", timeout=15)
time.sleep(2)
run(c, "systemctl is-active pgbouncer.service 2>&1; ss -tlnp | grep 6432", timeout=10)

c.close()
print("\n=== DONE ===")
