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

# 1. Find all listen 443
run(c, "sudo grep -rnE 'listen.*443' /etc/nginx/ /etc/nginx/conf.d/ 2>&1", timeout=10)
run(c, "sudo ls -la /etc/nginx/sites-enabled/ /etc/nginx/sites-available/", timeout=10)

# 2. Restore original (certbot's) from backup if we partially broke it
run(c, "sudo cp /etc/nginx/sites-enabled/aggrelay.bak /etc/nginx/sites-enabled/aggrelay 2>/dev/null; sudo nginx -t 2>&1", timeout=10)

# 3. Now precisely edit certbot's HTTP server block:
#    - delete the "if ($host = yh-ad.com) { return 301 ... }" block
#    - replace "return 404" with the full proxy location
run(c, """sudo python3 <<'PYEOF'
import re, pathlib
p = pathlib.Path("/etc/nginx/sites-enabled/aggrelay")
src = p.read_text()

# Remove the certbot-generated if($host=...) redirect block
src = re.sub(r'\n\s*if \(\$host = [^}]+\) \{\s*return 301[^}]+?\}\s*# managed by Certbot\n', '\n', src, flags=re.DOTALL)

# Replace "return 404;" with proxy location
proxy_block = '''    client_max_body_size 110m;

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
src = re.sub(r'\n\s*return 404; # managed by Certbot\n', '\n' + proxy_block, src)

p.write_text(src)
print(src)
PYEOF
echo ---python_done---""", timeout=20)

run(c, "sudo nginx -t 2>&1 && sudo systemctl reload nginx && echo ok", timeout=15)

# 4. Verify
run(c, "curl -fsS -m 5 -H 'Host: yh-ad.com' http://127.0.0.1/healthz 2>&1; echo local_http=$?", timeout=10)
run(c, "curl -fsS -m 10 https://yh-ad.com/healthz 2>&1; echo cf_https=$?", timeout=20)

c.close()
print("\n=== DONE ===", flush=True)
