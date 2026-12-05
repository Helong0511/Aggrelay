import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2500:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# ============ 1. Generate secrets on server ============
run(c, """bash -c '
PGPWD=$(openssl rand -hex 16)
RDS=$(openssl rand -hex 16)
JWT=$(openssl rand -hex 32)
WH=$(openssl rand -hex 24)
ADMINPWD=$(openssl rand -base64 18 | tr -d "/+=" | head -c 20)
printf "%s\\n%s\\n%s\\n%s\\n%s\\n" "$PGPWD" "$RDS" "$JWT" "$WH" "$ADMINPWD" > /tmp/secrets.txt
chmod 0600 /tmp/secrets.txt
echo generated'""", timeout=15)

# ============ 2. PostgreSQL: user + db + tuning ============
run(c, """sudo -u postgres bash -c '
PGPWD=$(sed -n 1p /tmp/secrets.txt)
psql -v ON_ERROR_STOP=1 <<SQL
CREATE ROLE aggrelay_api LOGIN PASSWORD '"'"'$PGPWD'"'"';
CREATE DATABASE aggrelay OWNER aggrelay_api;
SQL
echo pg_created'""", timeout=30)

run(c, """sudo tee /etc/postgresql/16/main/conf.d/aggrelay.conf > /dev/null <<'EOF'
# Aggrelay 生产调优（4C / 3.6GiB 主机）
max_connections = 60
shared_buffers = 256MB
effective_cache_size = 1GB
work_mem = 4MB
maintenance_work_mem = 64MB
wal_buffers = 8MB
checkpoint_completion_target = 0.9
random_page_cost = 1.1
effective_io_concurrency = 200
min_wal_size = 256MB
max_wal_size = 1GB
listen_addresses = '127.0.0.1'
EOF
echo pg_tuning_written""", timeout=15)
run(c, "sudo systemctl restart postgresql@16-main && sudo systemctl is-active postgresql@16-main", timeout=60)

# ============ 3. Redis: ACL ============
run(c, """sudo bash -c '
RDS=$(sed -n 2p /tmp/secrets.txt)
cat > /etc/aggrelay/redis-users.acl <<EOF
user default off
user aggrelay on >$RDS ~aggrelay:* +@all
EOF
chown root:redis /etc/aggrelay/redis-users.acl
chmod 0640 /etc/aggrelay/redis-users.acl
grep -q "^aclfile" /etc/redis/redis.conf && sed -i "s|^aclfile.*|aclfile /etc/aggrelay/redis-users.acl|" /etc/redis/redis.conf || echo "aclfile /etc/aggrelay/redis-users.acl" >> /etc/redis/redis.conf
grep "^aclfile" /etc/redis/redis.conf'""", timeout=15)
run(c, "sudo systemctl restart redis-server && sudo systemctl is-active redis-server && sleep 1 && sudo redis-cli ping 2>&1", timeout=60)

# ============ 4. aggrelay.env ============
run(c, """sudo bash -c '
PGPWD=$(sed -n 1p /tmp/secrets.txt)
RDS=$(sed -n 2p /tmp/secrets.txt)
JWT=$(sed -n 3p /tmp/secrets.txt)
WH=$(sed -n 4p /tmp/secrets.txt)
cat > /etc/aggrelay/aggrelay.env <<EOF
AGGRELAY_DB_PASSWORD=$PGPWD
AGGRELAY_REDIS_PASSWORD=$RDS
AGGRELAY_JWT_SECRET=$JWT
AGGRELAY_WEBHOOK_SECRET=$WH
EOF
chown root:aggrelay /etc/aggrelay/aggrelay.env
chmod 0640 /etc/aggrelay/aggrelay.env
echo env_written'""", timeout=15)

# ============ 5. config.yaml (based on official template) ============
run(c, """sudo bash -c '
sed -e "s/^Port: 8080/Port: 18080/" \\
    -e "s/^  Port: 6432/  Port: 5432/" \\
    -e "s|RootDir: ./data/files|RootDir: /data/Aggrelay/files|" \\
    /opt/Aggrelay/Aggrelay/configs/aggrelay-api.yaml.example > /etc/aggrelay/config.yaml
chown root:aggrelay /etc/aggrelay/config.yaml
chmod 0640 /etc/aggrelay/config.yaml
grep -nE "^Port|^  Port|RootDir" /etc/aggrelay/config.yaml'""", timeout=15)

# Verify PG + Redis connectivity with real creds
run(c, """sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a
PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -tAc "SELECT '"'"'pg_ok'"'"'" 2>&1
sudo -u redis redis-cli --user aggrelay -a "$AGGRELAY_REDIS_PASSWORD" --no-auth-warning ping 2>&1 || redis-cli --user aggrelay -a "$AGGRELAY_REDIS_PASSWORD" --no-auth-warning ping 2>&1'""", timeout=30)

c.close()
print("\n=== CFG DONE ===", flush=True)
