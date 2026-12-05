import paramiko, os, sys, tarfile, json, time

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
    if out and not quiet: print(out[-2500:])
    if err and not quiet: print("[stderr]", err[-600:])
    if not quiet: print(f"exit={ec}", flush=True)
    return ec, out

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

# 1. backend patch
backend_files = [
    "deploy/migrations/0014_role_policies.sql",
    "internal/authz/authz.go",
    "internal/api/me.go",
    "internal/api/authz.go",
    "internal/app/app.go",
]
tar_path = os.path.join(LOCAL, ".tmp", "aggrelay-rbac-patch.tar.gz")
with tarfile.open(tar_path, "w:gz") as t:
    for rel in backend_files:
        t.add(os.path.join(LOCAL, rel.replace("/", os.sep)), arcname=rel)
sftp = c.open_sftp(); sftp.put(tar_path, "/tmp/aggrelay-rbac-patch.tar.gz"); sftp.close()
run(c, "sudo tar -xzf /tmp/aggrelay-rbac-patch.tar.gz -C /opt/Aggrelay/Aggrelay", timeout=30)

ec, out = run(c, "cd /opt/Aggrelay/Aggrelay && export PATH=/usr/local/go/bin:$PATH && "
                 "GOGC=5 GOMAXPROCS=1 CGO_ENABLED=0 go build -gcflags=all=-l -o /tmp/aggrelay-api-new "
                 "-ldflags='-s -w' ./cmd/aggrelay-api 2>&1", timeout=900)
if ec != 0:
    print("*** BACKEND BUILD FAILED ***"); c.close(); sys.exit(1)

run(c, "sudo install -m 0755 -o aggrelay -g aggrelay /tmp/aggrelay-api-new /data/Aggrelay/bin/aggrelay-api", timeout=30)

# 2. migration 0014
ec, out = run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
                 "/data/Aggrelay/bin/aggrelay-migrate -config /etc/aggrelay/config.yaml "
                 "-dir /opt/Aggrelay/Aggrelay/deploy/migrations' 2>&1", timeout=120)
if ec != 0:
    print("*** MIGRATION FAILED ***"); c.close(); sys.exit(1)

run(c, "sudo systemctl restart aggrelay-go && sleep 5 && sudo systemctl is-active aggrelay-go && "
       "curl -fsS -m 10 http://127.0.0.1:18080/healthz; echo", timeout=60)

# 3. frontend patch
web_files = [
    "src/stores/auth.js", "src/router/index.js", "src/layouts/MainLayout.vue",
    "src/views/Files.vue", "src/views/Tasks.vue", "src/views/Notifications.vue",
]
sftp = c.open_sftp()
for rel in web_files:
    sftp.put(os.path.join(WEB, rel.replace("/", os.sep)), "/tmp/aggrelay-web/" + rel)
    print(f"  uploaded {rel}", flush=True)
sftp.close()

ec, out = run(c, "cd /tmp/aggrelay-web && npm run build 2>&1 | tail -6", timeout=600)
if ec != 0 or "built in" not in out:
    print("*** FRONTEND BUILD FAILED ***"); c.close(); sys.exit(1)
run(c, "sudo rm -rf /var/www/aggrelay/* && sudo cp -r /tmp/aggrelay-web/dist/* /var/www/aggrelay/ && "
       "sudo chown -R www-data:www-data /var/www/aggrelay", timeout=30)

# 4. role verification with temp users
def api(method, path, token=None, data=None, extra=None):
    hdr = ""
    if token: hdr += f" -H 'Authorization: Bearer {token}'"
    if data is not None:
        hdr += " -H 'Content-Type: application/json'"
        hdr += f" --data '{json.dumps(data)}'"
    if extra: hdr += " " + extra
    cmd = f"curl -sS -m 15 -X {method} http://127.0.0.1:18080{path}{hdr} -w '\\n%{{http_code}}'"
    _, out = run(c, cmd, timeout=30, quiet=True)
    body, _, code = out.rpartition("\n")
    return body, code

def login(u, p):
    body, code = api("POST", "/api/v1/auth/login", data={"username": u, "password": p})
    try: return json.loads(body).get("token", "")
    except Exception: return ""

admin = login("admin", "qQ0aZorkFaYCfYiNTSiS")
suffix = str(int(time.time()))[-6:]
members = {}
for role in ("member", "viewer"):
    uname = f"qa{role}{suffix}"
    pwd = "QaPass!2345" if role == "member" else "QaView!2345"
    body, code = api("POST", "/api/v1/users", admin, {"username": uname, "password": pwd},
                     "-H 'Idempotency-Key: qa-user-%s-%s'" % (role, suffix))
    print(f"create {role}: {code} {body[:120]}", flush=True)
    try: uid = json.loads(body).get("id") or json.loads(body).get("user_id")
    except Exception: uid = None
    if not uid:
        # 已存在则查列表
        b, _ = api("GET", "/api/v1/users?limit=200", admin)
        for it in json.loads(b).get("items", []):
            if it["username"] == uname: uid = it["id"]
    body, code = api("POST", "/api/v1/authz/roles", admin, {"user_id": uid, "role": role},
                     f"-H 'Idempotency-Key: qa-role-{role}-{suffix}'")
    print(f"bind {role}: {code}", flush=True)
    members[role] = {"uid": uid, "username": uname, "password": pwd, "token": login(uname, pwd)}

checks = [
    ("member", "GET", "/api/v1/files", 200),
    ("member", "GET", "/api/v1/users", 200),
    ("member", "GET", "/api/v1/registrations", 403),
    ("member", "GET", "/api/v1/authz/permissions", 403),
    ("member", "POST", "/api/v1/users", 403),
    ("viewer", "GET", "/api/v1/files", 200),
    ("viewer", "GET", "/api/v1/tasks", 200),
    ("viewer", "POST", "/api/v1/tasks", 403),
    ("viewer", "GET", "/api/v1/users", 403),
    ("viewer", "GET", "/api/v1/registrations", 403),
]
results = []
for role, method, path, expect in checks:
    tok = members[role]["token"]
    data = {"title": "qa"} if method == "POST" and path == "/api/v1/tasks" else ({"username": "x", "password": "12345678"} if method == "POST" else None)
    body, code = api(method, path, tok, data, f"-H 'Idempotency-Key: qa-check-{role}-{path.replace('/', '-')}-{suffix}'" if method == "POST" else None)
    ok = code == str(expect)
    results.append(ok)
    print(f"[{'OK' if ok else 'FAIL'}] {role} {method} {path} -> {code} (expect {expect})", flush=True)

# me 权限内容
body, code = api("GET", "/api/v1/auth/me", members["viewer"]["token"])
print("viewer me:", body[:400], flush=True)

# cleanup
uid_m = members["member"]["uid"]; uid_v = members["viewer"]["uid"]
sql = f"""DELETE FROM casbin_rule WHERE ptype='g' AND v0 IN ('{uid_m}','{uid_v}');
DELETE FROM users WHERE tenant_id='{TENANT}' AND username IN ('{members['member']['username']}','{members['viewer']['username']}');"""
sftp = c.open_sftp()
with sftp.open("/tmp/qa_cleanup.sql", "w") as f: f.write(sql)
sftp.close()
run(c, "sudo bash -c 'set -a; source /etc/aggrelay/aggrelay.env; set +a; "
       "PGPASSWORD=$AGGRELAY_DB_PASSWORD /usr/lib/postgresql/16/bin/psql -h 127.0.0.1 -U aggrelay_api -d aggrelay -f /tmp/qa_cleanup.sql'", timeout=30)
run(c, "sudo systemctl restart aggrelay-go && sleep 4 && sudo systemctl is-active aggrelay-go", timeout=60)

c.close()
print("\n=== RBAC DEPLOY", "PASS" if all(results) else "HAS FAILURES", "===", flush=True)
