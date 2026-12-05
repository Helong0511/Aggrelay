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

# Fix Nginx default server conflict
# The default server is in /etc/nginx/nginx.conf - comment out the server block
run(c, "sed -i '/server_name _/i \\    # default aggrelay server' /etc/nginx/nginx.conf && grep -n 'server_name' /etc/nginx/nginx.conf | head -5", timeout=5)

# Actually simpler: disable the default site if any, or just make our conf.d win
# Let's check what's in nginx.conf
run(c, "grep -n 'server {' /etc/nginx/nginx.conf; grep -rn 'server_name' /etc/nginx/conf.d/", timeout=5)

# Let's just make nginx.conf not have a default server (move our conf.d up)
# Actually, let's just remove/rename the default server block
run(c, "cp /etc/nginx/nginx.conf /etc/nginx/nginx.conf.bak && python3 -c \"\nimport re\nwith open('/etc/nginx/nginx.conf') as f: content = f.read()\n# Find and remove the default server block\nresult = re.sub(r'^\\s*server \\{[^}]*server_name\\s+_[^}]*\\n\\}', '', content, flags=re.MULTILINE|re.DOTALL)\nwith open('/etc/nginx/nginx.conf','w') as f: f.write(result)\n\" 2>&1; echo py_exit=$?", timeout=10)

run(c, "nginx -t 2>&1 && systemctl restart nginx.service && sleep 1 && curl -fsS http://127.0.0.1/healthz 2>&1; echo hz=$?", timeout=10)

# Bootstrap - need tenant UUID, username, password-stdin
# First generate a tenant UUID (or let bootstrap do it)
# Check what bootstrap needs - let's read help more carefully
run(c, "echo 'Admin@123456' | cd /data/Aggrelay && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD' && /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -tenant 00000000-0000-0000-0000-000000000001 -username admin -password-stdin 2>&1; echo bootstrap_exit=$?", timeout=15)

# If tenant UUID needed different format, try without -tenant (auto-generate)
run(c, "echo 'Admin@123456' | cd /data/Aggrelay && export AGGRELAY_DB_PASSWORD='REPLACE_WITH_PROD_PASSWORD' && /data/Aggrelay/bin/aggrelay-bootstrap -config /etc/aggrelay/config.yaml -username admin -password-stdin 2>&1; echo bootstrap2_exit=$?", timeout=15)

c.close()
print("\n=== DONE ===", flush=True)
