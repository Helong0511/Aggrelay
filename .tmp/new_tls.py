import paramiko, sys, time, uuid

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

tenant = str(uuid.uuid4())
print(f"tenant_id = {tenant}", flush=True)

# Bootstrap admin (password from secrets line 5)
run(c, f"""sudo bash -c '
ADMINPWD=$(sed -n 5p /tmp/secrets.txt)
echo "$ADMINPWD" | /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -tenant {tenant} -username admin -password-stdin
echo bootstrap_exit=$?'""", timeout=60)

# Nginx vhost
run(c, """sudo tee /etc/nginx/sites-available/aggrelay > /dev/null <<'EOF'
server {
    listen 80;
    listen [::]:80;
    server_name yh-ad.com;

    client_max_body_size 110m;

    location / {
        proxy_pass http://127.0.0.1:18080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_read_timeout 120s;
        proxy_send_timeout 120s;
        proxy_connect_timeout 15s;
    }
}
EOF
sudo ln -sf /etc/nginx/sites-available/aggrelay /etc/nginx/sites-enabled/aggrelay
sudo rm -f /etc/nginx/sites-enabled/default
sudo nginx -t && sudo systemctl reload nginx && echo nginx_configured""", timeout=30)

# Verify HTTP path through domain (via CF proxy)
run(c, "sleep 2; curl -fsS -m 15 https://yh-ad.com/healthz 2>&1; echo https_hz=$?; curl -sS -m 15 -o /dev/null -w 'http_code=%{http_code}\\n' http://yh-ad.com/healthz 2>&1", timeout=60)

# certbot TLS (HTTP-01 via nginx)
run(c, "sudo certbot --nginx -d yh-ad.com --non-interactive --agree-tos --register-unsafely-without-email 2>&1 | tail -12", timeout=180)

run(c, "sudo certbot certificates 2>&1 | tail -8", timeout=30)

c.close()
print("\n=== TLS DONE ===", flush=True)
