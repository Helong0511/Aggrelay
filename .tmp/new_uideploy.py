import paramiko, os, sys, tarfile, json, time, random

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"
LOCAL = r"e:\Aggrelay"
WEB = r"e:\Aggrelay-web"
TENANT = "179c7136-1f63-46f4-95ec-521a7c56eb3d"

def run(c, cmd, timeout=600, quiet=False):
    if not quiet: print(f"\n>>> {cmd[:160]}", flush=True)
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    err = se.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    if out and not quiet: print(out[-3000:])
    if err and not quiet: print("[stderr]", err[-800:])
    if not quiet: print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# ---------- 1. backend changed files -> tar ----------
backend_files = [
    "deploy/migrations/0013_registration.sql",
    "internal/tenant/store.go",
    "internal/registration/store.go",
    "internal/user/store.go",
    "internal/auth/jwt.go",
    "internal/api/login.go",
    "internal/api/me.go",
    "internal/api/registration.go",
    "internal/api/users.go",
    "internal/api/authz.go",
    "internal/audit/recorder.go",
    "internal/authz/authz.go",
    "internal/bootstrap/bootstrap.go",
    "internal/app/app.go",
]
tar_path = os.path.join(LOCAL, ".tmp", "aggrelay-patch.tar.gz")
with tarfile.open(tar_path, "w:gz") as t:
    for rel in backend_files:
        t.add(os.path.join(LOCAL, rel.replace("/", os.sep)), arcname=rel)
print(f"patch tar size: {os.path.getsize(tar_path)}", flush=True)

sftp = c.open_sftp()
sftp.put(tar_path, "/tmp/aggrelay-patch.tar.gz")
sftp.close()

run(c, "sudo tar -xzf /tmp/aggrelay-patch.tar.gz -C /opt/Aggrelay/Aggrelay && sudo ls /opt/Aggrelay/Aggrelay/internal/tenant /opt/Aggrelay/Aggrelay/internal/registration", timeout=30)

# ---------- 2. build api on server ----------
ec, out = run(c, "cd /opt/Aggrelay/Aggrelay && export PATH=/usr/local/go/bin:$PATH && "
                 "GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 go build -gcflags=all=-l -o /tmp/aggrelay-api-new "
                 "-ldflags='-s -w' ./cmd/aggrelay-api 2>&1", timeout=900)
if ec != 0:
    print("\n*** BACKEND BUILD FAILED, ABORT ***"); c.close(); sys.exit(1)

run(c, "sudo cp -a /data/Aggrelay/bin/aggrelay-api /data/Aggrelay/bin/aggrelay-api.bak.$(date +%s) && "
       "sudo install -m 0755 -o aggrelay -g aggrelay /tmp/aggrelay-api-new /data/Aggrelay/bin/aggrelay-api && "
       "ls -lh /data/Aggrelay/bin/aggrelay-api", timeout=30)

# ---------- 3. migration 0013 ----------
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml "
       "-dir /opt/Aggrelay/Aggrelay/deploy/migrations -dry-run'", timeout=60)
ec, out = run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
                 "/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml "
                 "-dir /opt/Aggrelay/Aggrelay/deploy/migrations' 2>&1", timeout=120)
if ec != 0:
    print("\n*** MIGRATION FAILED, ABORT ***"); c.close(); sys.exit(1)

# ---------- 4. seed new permissions for admin role ----------
perm_sql = f"""INSERT INTO casbin_rule (ptype, v0, v1, v2, v3) VALUES
('p','admin','{TENANT}','/api/v1/users','GET'),
('p','admin','{TENANT}','/api/v1/users','POST'),
('p','admin','{TENANT}','/api/v1/registrations','GET'),
('p','admin','{TENANT}','/api/v1/registrations','POST'),
('p','admin','{TENANT}','/api/v1/authz/roles','GET'),
('p','admin','{TENANT}','/api/v1/authz/roles','POST'),
('p','admin','{TENANT}','/api/v1/authz/roles','DELETE'),
('p','admin','{TENANT}','/api/v1/authz/permissions','GET'),
('p','admin','{TENANT}','/api/v1/authz/permissions','POST'),
('p','admin','{TENANT}','/api/v1/authz/permissions','DELETE')
ON CONFLICT DO NOTHING;
SELECT ptype,v0,v1,v2,v3 FROM casbin_rule WHERE v2 LIKE '/api/v1/%' ORDER BY v2,v3;"""
sftp = c.open_sftp()
with sftp.open("/tmp/aggrelay_perms.sql", "w") as f: f.write(perm_sql)
sftp.close()
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay "
       "-v ON_ERROR_STOP=1 -f /tmp/aggrelay_perms.sql'", timeout=60)

# ---------- 5. restart api ----------
run(c, "sudo systemctl restart aggrelay-go && sleep 5 && sudo systemctl is-active aggrelay-go && "
       "curl -fsS -m 10 http://127.0.0.1:18080/healthz; echo", timeout=60)

# ---------- 6. upload frontend ----------
web_files = [
    "index.html", "vite.config.js",
    "src/main.js", "src/App.vue",
    "src/assets/main.css",
    "src/utils/datetime.js", "src/utils/request.js", "src/utils/notify.js", "src/utils/logger.js", "src/utils/api-helper.js",
    "src/stores/auth.js",
    "src/router/index.js",
    "src/layouts/MainLayout.vue",
    "src/views/Login.vue", "src/views/Register.vue", "src/views/Dashboard.vue",
    "src/views/Files.vue", "src/views/Tasks.vue", "src/views/Notifications.vue",
    "src/views/Users.vue", "src/views/Permissions.vue", "src/views/NotFound.vue",
]
sftp = c.open_sftp()
for rel in web_files:
    lp = os.path.join(WEB, rel.replace("/", os.sep))
    rp = "/tmp/aggrelay-web/" + rel
    run(c, f"mkdir -p {os.path.dirname(rp)}", timeout=10, quiet=True)
    sftp.put(lp, rp)
    print(f"  uploaded {rel}", flush=True)
sftp.close()

ec, out = run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -20", timeout=600)
if "built in" not in out and "✓ built" not in out:
    print("\n*** FRONTEND BUILD FAILED, static dir untouched ***"); c.close(); sys.exit(1)

run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && "
       "sudo chown -R www-data:www-data /var/www/aggrelay && ls /var/www/aggrelay", timeout=30)

# ---------- 7. API verification ----------
_, out = run(c, f"""curl -sS -m 10 -X POST http://127.0.0.1:18080/api/v1/auth/login -H 'Content-Type: application/json' \\
  --data '{{"username":"admin","password":"qQ0aZorkFaYCfYiNTSiS"}}'""", timeout=20, quiet=True)
print("\nlogin(no tenant):", out[:300], flush=True)
token = json.loads(out).get("token", "")

for path in ["/api/v1/users", "/api/v1/registrations", "/api/v1/authz/roles", "/api/v1/authz/permissions"]:
    run(c, f"curl -sS -m 10 -H 'Authorization: Bearer {token}' -o /dev/null -w '{path}=%{{http_code}}\\n' http://127.0.0.1:18080{path}", timeout=20)

# ---------- 8. registration smoke test ----------
suffix = str(int(time.time()))[-6:]
smoke = f"smoke{suffix}"
_, out = run(c, f"""curl -sS -m 10 -X POST http://127.0.0.1:18080/api/v1/auth/register -H 'Content-Type: application/json' \\
  --data '{{"username":"{smoke}","email":"{smoke}@example.com","password":"Smoke!2345"}}'""", timeout=20, quiet=True)
print("register:", out[:300], flush=True)

_, out = run(c, f"curl -sS -m 10 -H 'Authorization: Bearer {token}' 'http://127.0.0.1:18080/api/v1/registrations?status=pending&limit=50'", timeout=20, quiet=True)
reg_id = ""
try:
    for item in json.loads(out).get("items", []):
        if item.get("username") == smoke:
            reg_id = item["id"]
except Exception as e:
    print("parse registrations failed:", e, out[:300], flush=True)
print("pending reg_id:", reg_id, flush=True)

uid = ""
if reg_id:
    _, out = run(c, f"""curl -sS -m 10 -X POST http://127.0.0.1:18080/api/v1/registrations/{reg_id}/approve \\
  -H 'Authorization: Bearer {token}' -H 'Content-Type: application/json' \\
  -H 'Idempotency-Key: smoke-approve-{suffix}-12345678' --data '{{"role":"viewer"}}'""", timeout=20, quiet=True)
    print("approve:", out[:400], flush=True)
    try: uid = json.loads(out).get("user_id", "")
    except Exception: pass

    run(c, f"curl -sS -m 10 -H 'Authorization: Bearer {token}' 'http://127.0.0.1:18080/api/v1/users?limit=200' | grep -o '{smoke}' | head -1", timeout=20)

# cleanup smoke data (user + registration + role binding)
clean_sql = f"""DELETE FROM casbin_rule WHERE ptype='g' AND v0='{uid}';
DELETE FROM users WHERE tenant_id='{TENANT}' AND username='{smoke}';
DELETE FROM registration_requests WHERE tenant_id='{TENANT}' AND username='{smoke}';"""
sftp = c.open_sftp()
with sftp.open("/tmp/aggrelay_smoke_cleanup.sql", "w") as f: f.write(clean_sql)
sftp.close()
if reg_id or uid:
    run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
           "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay "
           "-f /tmp/aggrelay_smoke_cleanup.sql'", timeout=30)

# ---------- 9. external site check ----------
run(c, "curl -fsS -m 10 https://yh-ad.com/ -o /dev/null -w 'site=%{http_code} size=%{size_download}\\n'; "
       "curl -fsS -m 10 https://yh-ad.com/healthz; echo", timeout=30)

c.close()
print("\n=== DEPLOY DONE ===", flush=True)
