import paramiko, sys

HOST = "47.103.121.97"; USER = "root"; PASSWORD = "He800407@@"

def run(c, cmd, timeout=30):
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

# Enable all services for boot
run(c, "systemctl enable aggrelay-go.service postgresql-16.service redis.service 2>&1", timeout=5)

# Check current ports - what's free?
run(c, "ss -tlnp | grep -E '80|443|8080|18080'", timeout=5)

# Write Nginx config - listen 0.0.0.0:80, proxy to 127.0.0.1:18080
# searxng is on 127.0.0.1:8080 (internal only) - we can coexist
nginx_conf = """server {
    listen 80;
    listen [::]:80;
    server_name _;

    client_max_body_size 200M;

    location / {
        proxy_pass http://127.0.0.1:18080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
        proxy_connect_timeout 60s;
    }

    location = /healthz {
        proxy_pass http://127.0.0.1:18080/healthz;
        access_log off;
    }
}
"""
sftp = c.open_sftp()
with sftp.open('/etc/nginx/conf.d/aggrelay.conf', 'w') as f:
    f.write(nginx_conf)
sftp.close()

run(c, "nginx -t 2>&1 && systemctl restart nginx.service && sleep 1 && systemctl is-active nginx.service", timeout=15)

# Test via Nginx port 80
run(c, "curl -fsS http://127.0.0.1/healthz 2>&1; echo nginx_hz=$?", timeout=5)
run(c, "curl -fsS http://127.0.0.1/readyz 2>&1; echo nginx_rz=$?", timeout=5)

# Run bootstrap to create admin user
run(c, "cd /data/Aggrelay && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD' && /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -create-admin -username admin -password 'Admin@123456' -email admin@localhost.local 2>&1; echo bootstrap_exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
