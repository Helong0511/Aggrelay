import paramiko, sys, os

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL_DIR = r"e:\Aggrelay-web"

def run(c, cmd, timeout=300):
    print(f"\n>>> {cmd[:140]}", flush=True)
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

# 1. Upload changed files
sftp = c.open_sftp()
changed = [
    'src/utils/request.js',
    'src/views/Users.vue',
    'src/views/Permissions.vue',
]
for rel in changed:
    local = os.path.join(LOCAL_DIR, rel.replace('/', os.sep))
    remote = '/tmp/aggrelay-web/' + rel
    print(f"  upload {rel}", flush=True)
    sftp.put(local, remote)
sftp.close()

# 2. Rebuild
run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -20", timeout=120)

# 3. Deploy
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && sudo chown -R www-data:www-data /var/www/aggrelay && echo deployed", timeout=15)

# 4. Verify
run(c, "curl -sS -m 8 -H 'Host: yh-ad.com' -o /dev/null -w 'root=%{http_code} ct=%{content_type}\\n' http://127.0.0.1/ ; curl -fsS -m 10 https://yh-ad.com/healthz 2>&1", timeout=20)

# 5. Verify login -> authz/permissions POST works
run(c, """TOKEN=$(curl -sS -X POST http://127.0.0.1/api/v1/auth/login -H 'Content-Type: application/json' -d '{"tenant_id":"179c7136-1f63-46f4-95ec-521a7c56eb3d","username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])') && curl -sS -m 8 -X POST http://127.0.0.1/api/v1/authz/permissions -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -H "Idempotency-Key: verify-$(date +%s)" -d '{"role":"admin","object":"/api/v1/metrics","action":"GET"}' -w '\\nHTTP=%{http_code}\\n' """, timeout=15)

c.close()
print("\n=== REDEPLOYED ===", flush=True)
