import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:200]}")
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

# Generate a tenant UUID
import uuid
tenant_uuid = str(uuid.uuid4())
print(f"\n*** Generated tenant UUID: {tenant_uuid} ***\n")

# Bootstrap with exported env
run(c, f"export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; export AGGRELAY_REDIS_PASSWORD='REPLACE_WITH_REDIS_PASSWORD'; export AGGRELAY_JWT_SECRET='tempkey_32chars_long_enough_xxxxx'; export AGGRELAY_WEBHOOK_SECRET='temp_webhook_secret_enough'; echo 'Admin@123456' | /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -tenant {tenant_uuid} -username admin -password-stdin 2>&1; echo bootstrap_exit=$?", timeout=30)

# Check what was created
run(c, f"export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD'; sudo -u postgres /usr/pgsql-16/bin/psql -U aggrelay -d aggrelay -c \"SELECT tenant_id, name FROM tenants; SELECT username, email FROM users;\" 2>&1; echo psql_exit=$?", timeout=10)

# Try login with the tenant UUID
run(c, f"curl -s -X POST http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' -d '{{\"tenant_id\":\"{tenant_uuid}\",\"username\":\"admin\",\"password\":\"Admin@123456\"}}' 2>&1; echo login_exit=$?", timeout=10)

# Try login via nginx port 80
run(c, f"curl -s -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' -d '{{\"tenant_id\":\"{tenant_uuid}\",\"username\":\"admin\",\"password\":\"Admin@123456\"}}' 2>&1; echo nginx_login_exit=$?", timeout=10)

# Check all services status
run(c, "echo '=== Services ==='; systemctl is-active aggrelay-go.service postgresql-16.service redis.service nginx.service pgbouncer.service 2>&1; echo '=== Ports ==='; ss -tlnp | grep -E '18080|80|5432|6379|6432'", timeout=10)

c.close()
print("\n=== DONE ===", flush=True)
