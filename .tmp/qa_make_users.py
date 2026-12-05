import paramiko, json, time

HOST = "43.159.228.15"; USER = "ubuntu"; PASSWORD = "`Z84K.75QseHW{c"

def run(c, cmd, timeout=60, quiet=True):
    _, so, se = c.exec_command(cmd, timeout=timeout)
    out = so.read().decode(errors="replace").strip()
    ec = so.channel.recv_exit_status()
    return ec, out

def api(c, method, path, token=None, data=None, extra=None):
    hdr = ""
    if token: hdr += f" -H 'Authorization: Bearer {token}'"
    if data is not None:
        hdr += " -H 'Content-Type: application/json'"
        hdr += f" --data '{json.dumps(data)}'"
    if extra: hdr += " " + extra
    cmd = f"curl -sS -m 15 -X {method} http://127.0.0.1:18080{path}{hdr} -w '\\n%{{http_code}}'"
    _, out = run(c, cmd)
    body, _, code = out.rpartition("\n")
    return body, code

c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect(HOST, port=22, username=USER, password=PASSWORD, timeout=30)

body, _ = api(c, "POST", "/api/v1/auth/login", data={"username": "admin", "password": "qQ0aZorkFaYCfYiNTSiS"})
admin = json.loads(body)["token"]
suffix = str(int(time.time()))[-5:]

out = {}
for role, pwd in (("member", "QaPass!2345"), ("viewer", "QaView!2345")):
    uname = f"uiqa{role}{suffix}"
    _, code = api(c, "POST", "/api/v1/users", admin, {"username": uname, "password": pwd},
                  f"-H 'Idempotency-Key: ui-user-{role}-{suffix}'")
    b, _ = api(c, "GET", "/api/v1/users?limit=200", admin)
    uid = next((it["id"] for it in json.loads(b).get("items", []) if it["username"] == uname), None)
    _, bcode = api(c, "POST", "/api/v1/authz/roles", admin, {"user_id": uid, "role": role},
                   f"-H 'Idempotency-Key: ui-role-{role}-{suffix}'")
    out[role] = {"username": uname, "password": pwd, "role_code": bcode, "uid": uid}
    print(role, uname, "role_code", bcode, flush=True)

c.close()
print(json.dumps(out, ensure_ascii=False))
