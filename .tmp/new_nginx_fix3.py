import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60):
    print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out: print(out[-2000:])
    if err: print("[stderr]", err[-400:])
    print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. Remove stray .bak from sites-enabled (it was symlinked into the dir)
run(c, "sudo rm -f /etc/nginx/sites-enabled/aggrelay.bak && sudo nginx -t 2>&1 && echo nginx_ok", timeout=15)
run(c, "cat /etc/nginx/sites-enabled/aggrelay", timeout=10)

# 2. Now edit certbot's file with a real Python script (uploaded via SFTP, no heredoc breakage)
py = """import re, pathlib

p = pathlib.Path('/etc/nginx/sites-enabled/aggrelay')
src = p.read_text()

# Remove "if ($host = yh-ad.com) { return 301 ... }" block
src = re.sub(r'\\n\\s*if \\(\\$host = [^}]+\\) \\{\\s*return 301[^}]+?\\}\\s*# managed by Certbot\\n', '\\n', src, flags=re.DOTALL)

proxy = '''    client_max_body_size 110m;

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
'''
src = re.sub(r'\\n\\s*return 404; # managed by Certbot\\n', '\\n' + proxy + '\\n', src)

p.write_text(src)
print(src)
print('---PATCHED---')
"""

sftp = c.open_sftp()
with sftp.open('/tmp/patch_nginx.py', 'w') as f:
    f.write(py)
sftp.close()

run(c, "sudo python3 /tmp/patch_nginx.py && sudo nginx -t 2>&1 && sudo systemctl reload nginx && echo reloaded", timeout=30)

# 3. Verify local
run(c, "curl -fsS -m 5 -H 'Host: yh-ad.com' http://127.0.0.1/healthz 2>&1; echo local_http=$?", timeout=10)
run(c, "curl -fsS -m 5 -k -H 'Host: yh-ad.com' https://127.0.0.1/healthz 2>&1; echo local_https=$?", timeout=10)

# 4. Verify CF chain from outside
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz 2>&1; echo cf_https=$?", timeout=20)

c.close()
print("\n=== ALL DONE ===", flush=True)
