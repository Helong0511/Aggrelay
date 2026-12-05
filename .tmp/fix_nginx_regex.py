import paramiko

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    if out: print(out[-1000:])
    if err: print("[stderr]", err[-200:])

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# Fix nginx regex — remove trailing slash requirement
new_vhost = r"""server {
    listen 80;
    listen [::]:80;
    server_name yh-ad.com;

    client_max_body_size 200m;

    root /var/www/aggrelay;
    index index.html;

    # API + health endpoints (no trailing slash required)
    location ~* ^/(api|healthz|readyz|metrics)(/|$) {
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

    location / {
        try_files $uri $uri/ /index.html;
    }
}

server {
    listen [::]:443 ssl ipv6only=on;
    listen 443 ssl;
    server_name yh-ad.com;

    ssl_certificate /etc/letsencrypt/live/yh-ad.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/yh-ad.com/privkey.pem;

    client_max_body_size 200m;

    root /var/www/aggrelay;
    index index.html;

    location ~* ^/(api|healthz|readyz|metrics)(/|$) {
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

    location / {
        try_files $uri $uri/ /index.html;
    }
}
"""

sftp = c.open_sftp()
with sftp.open('/tmp/aggrelay_vhost_fixed', 'w') as f: f.write(new_vhost)
sftp.close()

run(c, "sudo install -m 0644 /tmp/aggrelay_vhost_fixed /etc/nginx/sites-available/aggrelay && sudo nginx -t && sudo systemctl reload nginx && echo nginx_ok", timeout=15)

# Verify
run(c, "curl -sS -H 'Host: yh-ad.com' http://127.0.0.1/healthz && echo ''", timeout=10)
run(c, "curl -sS -H 'Host: yh-ad.com' http://127.0.0.1/readyz && echo ''", timeout=10)
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz && echo ''", timeout=15)

c.close()
print("\n=== NGINX FIXED ===", flush=True)
