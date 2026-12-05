import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1800:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Show current certbot-edited vhost
run(c, "cat /etc/nginx/sites-enabled/aggrelay", timeout=10)

# Rewrite: HTTP server block serves content directly (no 301), 443 keeps TLS
new_vhost = """# Managed by certbot (TLS) + manual edit removed HTTP->HTTPS redirect (CF Flexible mode)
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

server {
    listen [::]:443 ssl ipv6only=on; # managed by Certbot
    listen 443 ssl; # managed by Certbot
    server_name yh-ad.com;

    ssl_certificate /etc/letsencrypt/live/yh-ad.com/fullchain.pem; # managed by Certbot
    ssl_certificate_key /etc/letsencrypt/live/yh-ad.com/privkey.pem; # managed by Certbot

    client_max_body_size 110m;

    location / {
        proxy_pass http://127.0.0.1:18080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_read_timeout 120s;
        proxy_send_timeout 120s;
        proxy_connect_timeout 15s;
    }
}
"""
sftp = c.open_sftp()
with sftp.open('/tmp/aggrelay_vhost', 'w') as f:
    f.write(new_vhost)
sftp.close()
run(c, "sudo cp /etc/nginx/sites-enabled/aggrelay /etc/nginx/sites-enabled/aggrelay.bak && sudo install -m 0644 /tmp/aggrelay_vhost /etc/nginx/sites-available/aggrelay && sudo ln -sf /etc/nginx/sites-available/aggrelay /etc/nginx/sites-enabled/aggrelay && sudo nginx -t && sudo systemctl reload nginx && echo reloaded_ok", timeout=30)

# Verify CF chain from outside (CF HTTPS -> HTTP origin, no loop now)
run(c, "curl -fsS -m 5 -H 'Host: yh-ad.com' http://127.0.0.1/healthz 2>&1; echo hz_ok=$?", timeout=10)
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz 2>&1; echo external_https=$?", timeout=20)

# Also try login through CF HTTPS
run(c, """curl -sS -m 10 -X POST https://yh-ad.com/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{"tenant_id":"179c7136-1f63-46f4-95ec-521a7c56eb3d","username":"admin","password":"'$(sudo sed -n 5p /tmp/secrets.txt)'"}' \\
  2>&1 | head -c 400; echo login_exit=$?""", timeout=20)

c.close()
print("\n=== NGINX FIXED ===", flush=True)
