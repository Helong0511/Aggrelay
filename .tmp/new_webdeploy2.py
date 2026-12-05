import paramiko, sys, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL_DIR = r"e:\Aggrelay-web"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:140]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-3000:])
    if err: print("[stderr]", err[-500:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Clean up old dirs as sudo
run(c, "sudo rm -rf /tmp/aggrelay-web /tmp/aggrelay-web-build && mkdir -p /tmp/aggrelay-web && echo cleaned", timeout=15)

# 2. Upload files (as ubuntu user, /tmp is writable)
sftp = c.open_sftp()
files = {
    'index.html': 'index.html',
    'vite.config.js': 'vite.config.js',
    'src/main.js': 'src/main.js',
    'src/App.vue': 'src/App.vue',
    'src/assets/main.css': 'src/assets/main.css',
    'src/router/index.js': 'src/router/index.js',
    'src/stores/auth.js': 'src/stores/auth.js',
    'src/utils/request.js': 'src/utils/request.js',
    'src/layouts/MainLayout.vue': 'src/layouts/MainLayout.vue',
    'src/views/Login.vue': 'src/views/Login.vue',
    'src/views/Dashboard.vue': 'src/views/Dashboard.vue',
    'src/views/Files.vue': 'src/views/Files.vue',
    'src/views/Tasks.vue': 'src/views/Tasks.vue',
    'src/views/Notifications.vue': 'src/views/Notifications.vue',
    'src/views/Users.vue': 'src/views/Users.vue',
    'src/views/Permissions.vue': 'src/views/Permissions.vue',
}
for local_rel, remote_rel in files.items():
    local_path = os.path.join(LOCAL_DIR, local_rel.replace('/', os.sep))
    remote_path = '/tmp/aggrelay-web/' + remote_rel
    # ensure subdirs exist
    dir_path = os.path.dirname(remote_path)
    run(c, f"mkdir -p {dir_path}", timeout=5)
    print(f"  upload {local_rel}", flush=True)
    sftp.put(local_path, remote_path)
sftp.close()
print("\n*** UPLOAD DONE ***\n")

# 3. Create package.json
pkg_json = '''{
  "name": "aggrelay-web",
  "private": true,
  "version": "0.1.0",
  "type": "module",
  "scripts": {
    "dev": "vite",
    "build": "vite build",
    "preview": "vite preview"
  },
  "dependencies": {
    "axios": "^1.7.0",
    "element-plus": "^2.8.0",
    "@element-plus/icons-vue": "^2.3.0",
    "pinia": "^2.2.0",
    "vue": "^3.5.0",
    "vue-router": "^4.4.0"
  },
  "devDependencies": {
    "@vitejs/plugin-vue": "^5.1.0",
    "vite": "^5.4.0"
  }
}'''
sftp = c.open_sftp()
with sftp.open('/tmp/aggrelay-web/package.json', 'w') as f: f.write(pkg_json)
sftp.close()

# 4. npm install + build
run(c, "cd /tmp/aggrelay-web && npm install --no-audit --no-fund 2>&1 | tail -10", timeout=300)
run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -30", timeout=180)

# 5. Verify build
run(c, "ls -la /tmp/aggrelay-web/dist/ 2>&1; du -sh /tmp/aggrelay-web/dist/", timeout=10)

# 6. Deploy to nginx static dir
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && ls /var/www/aggrelay/", timeout=15)

# 7. Update nginx vhost
new_vhost = """server {
    listen 80;
    listen [::]:80;
    server_name yh-ad.com;

    client_max_body_size 200m;

    root /var/www/aggrelay;
    index index.html;

    location ~* ^/(api|healthz|readyz|metrics)/ {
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

    location ~* ^/(api|healthz|readyz|metrics)/ {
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
with sftp.open('/tmp/aggrelay_vhost_final', 'w') as f: f.write(new_vhost)
sftp.close()

run(c, "sudo install -m 0644 /tmp/aggrelay_vhost_final /etc/nginx/sites-available/aggrelay && sudo nginx -t && sudo systemctl reload nginx && echo nginx_ok", timeout=15)

# 8. Verify
run(c, "curl -sS -m 8 -H 'Host: yh-ad.com' -o /dev/null -w 'root_code=%{http_code} size=%{size_download} ct=%{content_type}\\n' http://127.0.0.1/; curl -sS -m 8 -H 'Host: yh-ad.com' -o /dev/null -w 'login_code=%{http_code} size=%{size_download}\\n' http://127.0.0.1/login; curl -sS -m 8 -H 'Host: yh-ad.com' -o /dev/null -w 'healthz_code=%{http_code}\\n' http://127.0.0.1/healthz", timeout=20)

# 9. External CF verification
run(c, "curl -fsS -m 10 https://yh-ad.com/ -o /dev/null -w 'cf_root_code=%{http_code} size=%{size_download}\\n' 2>&1; curl -fsS -m 10 https://yh-ad.com/healthz 2>&1", timeout=20)

# 10. Login test
run(c, """curl -sS -m 12 -X POST https://yh-ad.com/api/v1/auth/login \\
  -H 'Content-Type: application/json' \\
  --data '{"tenant_id":"179c7136-1f63-46f4-95ec-521a7c56eb3d","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}' \\
  2>&1 | head -c 200; echo""", timeout=20)

c.close()
print("\n=== FRONTEND DEPLOYED ===", flush=True)
