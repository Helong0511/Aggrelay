import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
INDEX_LOCAL = r"e:\Aggrelay\deploy\web\index.html"

def run(c, cmd, timeout=30):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-1500:])
    if err: print("[stderr]", err[-300:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Create static dir, upload HTML
run(c, "sudo mkdir -p /var/www/aggrelay && sudo chown -R www-data:www-data /var/www/aggrelay && echo dir_ready", timeout=10)
sftp = c.open_sftp()
sftp.put(INDEX_LOCAL, "/tmp/aggrelay-index.html")
sftp.close()
run(c, "sudo cp /tmp/aggrelay-index.html /var/www/aggrelay/index.html && sudo chown www-data:www-data /var/www/aggrelay/index.html && ls -la /var/www/aggrelay/", timeout=10)

# 2. Rewrite nginx vhost
new_vhost = """# Aggrelay vhost — static login page + API proxy
server {
    listen 80;
    listen [::]:80;
    server_name yh-ad.com;

    client_max_body_size 110m;

    # Static login page for / and /login
    root /var/www/aggrelay;
    index index.html;

    location = / {
        try_files /index.html =404;
    }

    location = /login {
        try_files /index.html =404;
    }

    # API proxy — everything else goes to Go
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

    root /var/www/aggrelay;
    index index.html;

    location = / {
        try_files /index.html =404;
    }

    location = /login {
        try_files /index.html =404;
    }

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
with sftp.open('/tmp/aggrelay_vhost2', 'w') as f:
    f.write(new_vhost)
sftp.close()

run(c, "sudo install -m 0644 /tmp/aggrelay_vhost2 /etc/nginx/sites-available/aggrelay && sudo ln -sf /etc/nginx/sites-available/aggrelay /etc/nginx/sites-enabled/aggrelay && sudo rm -f /etc/nginx/sites-enabled/default && sudo nginx -t && sudo systemctl reload nginx && echo reloaded_ok", timeout=15)

# 3. Verify local
run(c, "curl -sS -m 5 -H 'Host: yh-ad.com' -o /dev/null -w 'root_code=%{http_code} ct=%{content_type}\\n' http://127.0.0.1/; curl -sS -m 5 -H 'Host: yh-ad.com' -o /dev/null -w 'login_code=%{http_code} ct=%{content_type}\\n' http://127.0.0.1/login; curl -sS -m 5 -H 'Host: yh-ad.com' -o /dev/null -w 'healthz_code=%{http_code}\\n' http://127.0.0.1/healthz; curl -sS -m 5 -H 'Host: yh-ad.com' -o /dev/null -w 'api_code=%{http_code}\\n' http://127.0.0.1/api/v1/auth/login", timeout=20)

# 4. External verification via CF
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz 2>&1; echo cf_hz=$?; curl -sS -m 10 https://yh-ad.com/ -o /dev/null -w 'cf_root_code=%{http_code} ct=%{content_type}\\n' 2>&1", timeout=25)

c.close()
print("\n=== STATIC UP ===", flush=True)
